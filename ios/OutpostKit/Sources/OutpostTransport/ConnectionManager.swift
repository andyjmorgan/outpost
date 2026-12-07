import Foundation
import os

/// What the manager needs from the relay. `RelayAPI` in the app, a fake in tests.
public protocol RelayClient: Sendable {
    func hosts() async throws -> [RelayHost]
    func ticket() async throws -> String
}

extension RelayAPI: RelayClient {}

/// What the manager needs from an open channel.
public protocol HostConnection: AnyObject, Sendable {
    var hostId: String { get }
    func call(_ method: String, _ params: JSONValue?, timeout: Duration) async throws -> JSONValue
    func notifications(_ method: String) async -> AsyncStream<JSONValue>
    func notify(_ method: String, _ params: JSONValue?) async
    func close() async
    func waitForClose() async -> CloseReason
    var closeReason: CloseReason? { get async }
}

extension HostChannel: HostConnection {}

public struct OpenRequest: Sendable {
    public let hostId: String
    public let hostKey: Data
    public let pattern: NoisePattern
    public let ticket: String
}

public struct Toast: Equatable, Sendable {
    public enum Kind: Sendable { case loading, success, error }
    public enum Action: Equatable, Sendable { case retry(hostId: String) }

    public let id: String
    public let kind: Kind
    public let title: String
    public var trailing: String?
    public var action: Action?
    /// nil = until replaced or dismissed.
    public var duration: Duration?
}

public enum ToastEvent: Equatable, Sendable {
    case show(Toast)
    case dismiss(id: String)
}

/// One connection per machine, shared by every screen, with the web's recovery rules.
public actor ConnectionManager {
    static let maxHostIdBytes = 128
    public static let waits: [Duration] = [.seconds(2), .seconds(5), .seconds(10), .seconds(20)]
    public static let attempts = 5
    static let gaveUpWatch: Duration = .seconds(30)
    static let relayPoll: Duration = .seconds(5)
    static let probeTimeout: Duration = .seconds(4)
    static let firstToastGrace: Duration = .milliseconds(600)
    /// A moved path is back within one round trip; a try can still land on the restarting server, which answers 503.
    static let quietWaits: [Duration] = [.milliseconds(300), .milliseconds(900)]

    private let relay: RelayClient
    private let mux: (any MuxDialer)?
    private let identity: Identity
    private let pins: PinStore
    private let identityToken: @Sendable () async throws -> String
    private let open: @Sendable (OpenRequest) async throws -> HostConnection
    private let sleep: @Sendable (Duration) async throws -> Void
    private var onTrusted: (@Sendable (String, HostConnection) async -> Void)?
    private var onConnected: (@Sendable (String, HostConnection) async -> Void)?

    /// Called each time a new connection to a machine is made.
    public func whenConnected(_ handler: @escaping @Sendable (String, HostConnection) async -> Void) {
        onConnected = handler
    }

    /// Called once each time a machine accepts this device's sign-in and is pinned.
    public func whenTrusted(_ handler: @escaping @Sendable (String, HostConnection) async -> Void) {
        onTrusted = handler
    }

    private var live: [String: HostConnection] = [:]
    private var dials: [String: Task<HostConnection, Error>] = [:]
    private var recoveries: [String: Recovery] = [:]
    private var gaveUp: [String: Task<Void, Never>] = [:]
    private var names: [String: String] = [:]
    /// The identity token each machine last refused, so it is not offered again until it changes.
    private var refusedTokens: [String: String] = [:]
    private var relayDown = false
    /// Machines still reopening after the shared socket dropped. One Outpost toast stands for all of them.
    private var socketOutage: Set<String> = []
    private var outpostToastShown = false
    private var outageReconnected = false
    private var relayPollTask: Task<Void, Never>?
    private var hostsInFlight: Task<[RelayHost], Error>?
    private var ended = false

    private let toastContinuation: AsyncStream<ToastEvent>.Continuation
    public nonisolated let toasts: AsyncStream<ToastEvent>
    private let backListeners = OSAllocatedUnfairLock(initialState: [UUID: AsyncStream<String>.Continuation]())
    /// The id of each machine as it is reached again, so screens can re-subscribe. Every read is its own stream:
    /// one stream shared by several screens hands each id to only one of them.
    public nonisolated var back: AsyncStream<String> {
        let (stream, continuation) = AsyncStream<String>.makeStream()
        let id = UUID()
        backListeners.withLock { $0[id] = continuation }
        continuation.onTermination = { [backListeners] _ in _ = backListeners.withLock { $0.removeValue(forKey: id) } }
        return stream
    }

    private struct Recovery {
        var attempt = 0
        var running = false
        var afterRelay: Bool
        var quiet = false
        var shared = false
        var quietTries = 0
        var timer: Task<Void, Never>?
    }

    public init(relay: RelayClient, identity: Identity, pins: PinStore,
                identityToken: @escaping @Sendable () async throws -> String,
                open: @escaping @Sendable (OpenRequest) async throws -> HostConnection,
                sleep: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) }) {
        self.init(relay: relay, identity: identity, pins: pins, identityToken: identityToken, open: open, mux: nil, sleep: sleep)
    }

    init(relay: RelayClient, identity: Identity, pins: PinStore,
         identityToken: @escaping @Sendable () async throws -> String,
         open: @escaping @Sendable (OpenRequest) async throws -> HostConnection,
         mux: (any MuxDialer)?,
         sleep: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) }) {
        self.mux = mux
        self.relay = relay
        self.identity = identity
        self.pins = pins
        self.identityToken = identityToken
        self.open = open
        self.sleep = sleep
        (toasts, toastContinuation) = AsyncStream<ToastEvent>.makeStream()
    }

    /// The live app wiring: real sockets to `server`.
    public static func live(server: URL, relay: RelayAPI, identity: Identity, pins: PinStore,
                            identityToken: @escaping @Sendable () async throws -> String) -> ConnectionManager {
        let mux = RelayMuxPool(server: server, ticket: { try await relay.ticketV2() }, features: { try await relay.features() })
        return ConnectionManager(relay: relay, identity: identity, pins: pins, identityToken: identityToken, open: { request in
            try await HostChannel.open(server: server, hostId: request.hostId, hostKey: request.hostKey,
                                       identity: identity, pattern: request.pattern, ticket: request.ticket)
        }, mux: mux)
    }

    // MARK: Connecting

    /// The established or in-flight connection to `hostId`, dialling if there is none.
    public func connect(_ hostId: String) async throws -> HostConnection {
        if ended { throw ChannelClosed(.known(.signedOut)) }
        if let conn = live[hostId] {
            if await conn.closeReason == nil { return conn }
            if live[hostId] === conn { live[hostId] = nil }
        }
        if let dial = dials[hostId] { return try await dial.value }
        let dial = Task { try await self.dial(hostId) }
        dials[hostId] = dial
        do {
            let conn = try await dial.value
            dials[hostId] = nil
            if ended {
                await conn.close()
                throw ChannelClosed(.known(.signedOut))
            }
            live[hostId] = conn
            connected(hostId, conn)
            return conn
        } catch {
            dials[hostId] = nil
            throw error
        }
    }

    private func connected(_ hostId: String, _ conn: HostConnection) {
        if let watcher = gaveUp.removeValue(forKey: hostId) {
            watcher.cancel()
            toastContinuation.yield(.dismiss(id: Self.toastId(hostId)))
        }
        backListeners.withLock { listeners in listeners.values.forEach { $0.yield(hostId) } }
        Task {
            let reason = await conn.waitForClose()
            self.closed(hostId, conn, reason)
        }
    }

    private func closed(_ hostId: String, _ conn: HostConnection, _ reason: CloseReason) {
        guard live[hostId] === conn else { return }
        live[hostId] = nil
        switch reason {
        case .known(.localClose): return
        case .known(.relayMoved): recover(hostId, now: true, quiet: true)
        case .known(.sharedSocketClosed): recover(hostId, shared: true)
        default: recover(hostId)
        }
    }

    private func dial(_ hostId: String) async throws -> HostConnection {
        let hosts = try await fetchHosts()
        let pin: PinnedHost?
        do { pin = try await pins.pin(for: hostId) } catch { throw ChannelClosed(.error("this device's keys can't be read yet")) }
        guard let listed = hosts.first(where: { $0.hostId == hostId }) else { throw ChannelClosed(.known(.notYours)) }
        names[hostId] = listed.name ?? pin?.name
        guard let keyHex = listed.hostKey, listed.online, let hostKey = listed.dialableKey else {
            throw ChannelClosed(.known(.hostOffline))
        }
        showReconnectingIfRecovering(hostId)
        if let pin, pin.hostKey != keyHex { throw ChannelClosed(.known(.hostKeyChanged)) }
        if pin != nil {
            do {
                let conn = try await openWithTicket(hostId, hostKey, .kk)
                if let onConnected { Task { await onConnected(hostId, conn) } }
                return conn
            } catch let closed as ChannelClosed where closed.reason == .known(.unknownClient) {}
        }
        let token = try await identityToken()
        if refusedTokens[hostId] == token { throw ChannelClosed(.known(.notTrusted)) }
        let conn = try await openWithTicket(hostId, hostKey, .ik)
        do {
            _ = try await conn.call("auth.token", .object(["idToken": .string(token)]), timeout: .seconds(30))
        } catch is RpcError {
            await conn.close()
            refusedTokens[hostId] = token
            throw ChannelClosed(.known(.notTrusted))
        } catch let closed as ChannelClosed where closed.reason == .known(.notTrusted) {
            throw closed
        }
        try await pins.pin(PinnedHost(
            hostId: hostId, hostKey: keyHex, name: listed.name ?? pin?.name ?? "",
            pairedAt: pin?.pairedAt ?? ISO8601DateFormatter().string(from: Date())
        ))
        if let onTrusted { Task { await onTrusted(hostId, conn) } }
        if let onConnected { Task { await onConnected(hostId, conn) } }
        return conn
    }

    private func openWithTicket(_ hostId: String, _ hostKey: Data, _ pattern: NoisePattern) async throws -> HostConnection {
        if let mux, let socket = await mux.channel(for: hostId) {
            do {
                return try await HostChannel.open(socket: socket, hostId: hostId, hostKey: hostKey, identity: identity, pattern: pattern)
            } catch {
                socket.close()
                throw error
            }
        }
        for attempt in 0..<2 {
            let ticket = try await fetchTicket()
            do {
                return try await open(OpenRequest(hostId: hostId, hostKey: hostKey, pattern: pattern, ticket: ticket))
            } catch is TicketRefused {
                if attempt == 1 { throw ChannelClosed(.known(.serverError)) }
            }
        }
        throw ChannelClosed(.known(.serverError))
    }

    private func fetchTicket() async throws -> String {
        do {
            return try await relay.ticket()
        } catch let status as RelayStatusError {
            throw ChannelClosed(status.status == 401 ? .known(.signedOut) : .known(.serverError))
        } catch {
            throw ChannelClosed(.known(.serverError))
        }
    }

    /// Single flight. A network error, timeout or 5xx marks the relay unreachable; any other answer marks it reachable.
    public func fetchHosts() async throws -> [RelayHost] {
        if let inFlight = hostsInFlight { return try await inFlight.value }
        let task = Task { try await self.relay.hosts() }
        hostsInFlight = task
        defer { hostsInFlight = nil }
        do {
            let hosts = try await task.value.filter { $0.hostId.utf8.count <= Self.maxHostIdBytes }
            relayReachable()
            return hosts
        } catch let status as RelayStatusError {
            if status.status >= 500 { relayUnreachable() } else { relayReachable() }
            if status.status == 401 { throw ChannelClosed(.known(.signedOut)) }
            throw ChannelClosed(.error("the server answered \(status.status)"))
        } catch {
            relayUnreachable()
            throw ChannelClosed(.error(String(describing: error)))
        }
    }

    // MARK: Recovery

    /// quiet: the relay closed only this path and the machine is still online, so it is reopened at once and nothing is shown.
    /// shared: the socket every machine uses dropped, so the Outpost toast speaks for this machine.
    public func recover(_ hostId: String, now: Bool = false, quiet: Bool = false, shared: Bool = false) {
        guard !ended else { return }
        if let existing = recoveries[hostId], !now || existing.running { return }
        var state = recoveries[hostId] ?? Recovery(afterRelay: relayDown, quiet: quiet, shared: shared)
        if recoveries[hostId] == nil, shared { startOutage(hostId) }
        if let watcher = gaveUp.removeValue(forKey: hostId) { watcher.cancel() }
        state.timer?.cancel()
        state.timer = nil
        recoveries[hostId] = state
        guard !relayDown else { return }
        state.attempt += 1
        state.running = true
        recoveries[hostId] = state
        let attempt = state.attempt
        Task { await self.attempt(hostId, attempt) }
    }

    private func attempt(_ hostId: String, _ attempt: Int) async {
        do {
            _ = try await connect(hostId)
            guard let state = recoveries.removeValue(forKey: hostId) else { return }
            if !state.quiet, !state.afterRelay, !state.shared, !(attempt == 1 && pendingFirstToast.contains(hostId)) {
                toastContinuation.yield(.show(Toast(id: Self.toastId(hostId), kind: .success,
                                                    title: "Reconnected to \(name(hostId))", duration: .seconds(2))))
            }
            pendingFirstToast.remove(hostId)
            endOutage(hostId, reconnected: true)
        } catch {
            pendingFirstToast.remove(hostId)
            guard var state = recoveries[hostId] else { return }
            state.running = false
            recoveries[hostId] = state
            if relayDown { return }
            let reason = (error as? ChannelClosed)?.reason ?? .error(String(describing: error))
            if state.quiet, !reason.isFinal {
                if state.quietTries < Self.quietWaits.count {
                    let wait = Self.quietWaits[state.quietTries]
                    state.quietTries += 1
                    state.attempt -= 1
                    state.timer = Task {
                        try? await self.sleep(wait)
                        guard !Task.isCancelled else { return }
                        self.recover(hostId, now: true)
                    }
                    recoveries[hostId] = state
                    return
                }
                state.quiet = false
                state.attempt = 0
                recoveries[hostId] = state
                recover(hostId, now: true)
                return
            }
            if reason == .known(.hostOffline) {
                recoveries[hostId] = nil
                endOutage(hostId)
                pendingFirstToast.remove(hostId)
                toastContinuation.yield(.dismiss(id: Self.toastId(hostId)))
                watchUntilOnline(hostId)
                return
            }
            if reason.isFinal {
                recoveries[hostId] = nil
                endOutage(hostId)
                toastContinuation.yield(.show(Toast(id: Self.toastId(hostId), kind: .error,
                                                    title: reason.message, duration: .seconds(8))))
                return
            }
            if state.attempt >= Self.attempts {
                recoveries[hostId] = nil
                endOutage(hostId)
                giveUp(hostId)
                return
            }
            let wait = Self.waits[state.attempt - 1]
            state.timer = Task {
                try? await self.sleep(wait)
                guard !Task.isCancelled else { return }
                self.recover(hostId, now: true)
            }
            recoveries[hostId] = state
        }
    }

    private var pendingFirstToast: Set<String> = []

    /// Called from inside the dial, once the relay has named the machine.
    private func showReconnectingIfRecovering(_ hostId: String) {
        guard let state = recoveries[hostId], state.running, !state.quiet, !state.shared else { return }
        if state.attempt == 1 {
            if state.afterRelay { return }
            // iOS suspends sockets on every backgrounding; a reconnect that finishes quickly shows no toast at all.
            pendingFirstToast.insert(hostId)
            Task {
                try? await self.sleep(Self.firstToastGrace)
                self.showDelayedFirstToast(hostId)
            }
            return
        }
        toastContinuation.yield(.show(Toast(id: Self.toastId(hostId), kind: .loading,
                                            title: "Reconnecting to \(name(hostId))…",
                                            trailing: "Try \(state.attempt) of \(Self.attempts)")))
    }

    private func showDelayedFirstToast(_ hostId: String) {
        guard pendingFirstToast.remove(hostId) != nil, recoveries[hostId]?.attempt == 1 else { return }
        toastContinuation.yield(.show(Toast(id: Self.toastId(hostId), kind: .loading,
                                            title: "Reconnecting to \(name(hostId))…")))
    }

    private func giveUp(_ hostId: String) {
        toastContinuation.yield(.show(Toast(
            id: Self.toastId(hostId), kind: .error, title: "Could not reconnect to \(name(hostId))",
            action: .retry(hostId: hostId)
        )))
        watchUntilOnline(hostId)
    }

    /// Laptops sleep: a machine the relay lists as offline is not dialled again until the relay lists it online.
    private func watchUntilOnline(_ hostId: String) {
        gaveUp[hostId]?.cancel()
        gaveUp[hostId] = Task {
            while !Task.isCancelled {
                try? await self.sleep(Self.gaveUpWatch)
                guard !Task.isCancelled else { return }
                if let hosts = try? await self.fetchHosts(), hosts.contains(where: { $0.hostId == hostId && $0.online }) {
                    self.recover(hostId)
                    return
                }
            }
        }
    }

    public func retry(_ hostId: String) {
        recover(hostId)
    }

    // MARK: Relay outage

    private func relayUnreachable() {
        guard !relayDown else { return }
        relayDown = true
        for (hostId, var state) in recoveries {
            state.timer?.cancel()
            state.timer = nil
            state.attempt = 0
            state.afterRelay = true
            recoveries[hostId] = state
            toastContinuation.yield(.dismiss(id: Self.toastId(hostId)))
        }
        for (hostId, watcher) in gaveUp {
            watcher.cancel()
            toastContinuation.yield(.dismiss(id: Self.toastId(hostId)))
        }
        showOutpostReconnecting()
        relayPollTask = Task {
            while !Task.isCancelled {
                try? await self.sleep(Self.relayPoll)
                guard !Task.isCancelled else { return }
                _ = try? await self.fetchHosts()
            }
        }
    }

    private func relayReachable() {
        guard relayDown else { return }
        relayDown = false
        relayPollTask?.cancel()
        relayPollTask = nil
        if socketOutage.isEmpty { showOutpostReconnected() }
        let waiting = Set(recoveries.keys).union(gaveUp.keys)
        for hostId in waiting { recover(hostId, now: true) }
    }

    // MARK: Shared socket outage

    private func startOutage(_ hostId: String) {
        let first = socketOutage.isEmpty
        socketOutage.insert(hostId)
        guard first, !outpostToastShown else { return }
        // As for one machine: a socket that iOS suspended and that comes straight back shows nothing.
        Task {
            try? await self.sleep(Self.firstToastGrace)
            if !self.socketOutage.isEmpty { self.showOutpostReconnecting() }
        }
    }

    private func endOutage(_ hostId: String, reconnected: Bool = false) {
        guard socketOutage.remove(hostId) != nil else { return }
        outageReconnected = outageReconnected || reconnected
        guard socketOutage.isEmpty, !relayDown else { return }
        if outageReconnected {
            showOutpostReconnected()
        } else if outpostToastShown {
            outpostToastShown = false
            toastContinuation.yield(.dismiss(id: Self.relayToastId))
        }
    }

    private func showOutpostReconnecting() {
        guard !outpostToastShown else { return }
        outpostToastShown = true
        toastContinuation.yield(.show(Toast(id: Self.relayToastId, kind: .loading, title: "Reconnecting to Outpost…")))
    }

    private func showOutpostReconnected() {
        outageReconnected = false
        guard outpostToastShown else { return }
        outpostToastShown = false
        toastContinuation.yield(.show(Toast(id: Self.relayToastId, kind: .success,
                                            title: "Reconnected to Outpost", duration: .seconds(2))))
    }

    // MARK: Wake-up

    /// The app came to the foreground or the network came back.
    public func wake() async {
        await mux?.check()
        if relayDown { _ = try? await fetchHosts() }
        for hostId in recoveries.keys { recover(hostId, now: true) }
        for hostId in gaveUp.keys { recover(hostId) }
        for (hostId, conn) in live where recoveries[hostId] == nil {
            Task { await self.probe(hostId, conn) }
        }
    }

    /// Doesn't trust a socket that only looks open.
    private func probe(_ hostId: String, _ conn: HostConnection) async {
        do {
            _ = try await conn.call("host.info", nil, timeout: Self.probeTimeout)
        } catch is RpcError {
        } catch {
            guard live[hostId] === conn, await conn.closeReason == nil else { return }
            live[hostId] = nil
            await conn.close()
            recover(hostId)
        }
    }

    /// The person accepted a machine's new key. The next dial is a first contact.
    public func acceptNewKey(_ hostId: String) async throws -> HostConnection {
        try await pins.unpin(hostId)
        return try await connect(hostId)
    }

    /// A machine removed from the account: close without recovering and drop its toast.
    public func forget(_ hostId: String) async {
        recoveries.removeValue(forKey: hostId)?.timer?.cancel()
        gaveUp.removeValue(forKey: hostId)?.cancel()
        pendingFirstToast.remove(hostId)
        endOutage(hostId)
        if let conn = live.removeValue(forKey: hostId) { await conn.close() }
        try? await pins.unpin(hostId)
        toastContinuation.yield(.dismiss(id: Self.toastId(hostId)))
    }

    /// Signing out: every channel closes and nothing dials again, so the next account starts from nothing.
    public func end() async {
        ended = true
        recoveries.values.forEach { $0.timer?.cancel() }
        recoveries = [:]
        gaveUp.values.forEach { $0.cancel() }
        gaveUp = [:]
        dials.values.forEach { $0.cancel() }
        dials = [:]
        pendingFirstToast = []
        socketOutage = []
        relayPollTask?.cancel()
        relayPollTask = nil
        onTrusted = nil
        onConnected = nil
        let open = live
        live = [:]
        for conn in open.values { await conn.close() }
        toastContinuation.finish()
        backListeners.withLock { listeners in
            listeners.values.forEach { $0.finish() }
            listeners = [:]
        }
    }

    /// Cancels polls and timers when the app goes to the background. Sockets are left to the system.
    public func suspend() {
        for (hostId, var state) in recoveries {
            state.timer?.cancel()
            state.timer = nil
            recoveries[hostId] = state
        }
        relayPollTask?.cancel()
        relayPollTask = nil
    }

    private func name(_ hostId: String) -> String {
        if let name = names[hostId], !name.isEmpty { return name }
        return "your machine"
    }

    static func toastId(_ hostId: String) -> String { "connection-\(hostId)" }
    static let relayToastId = "outpost-connection"
}
