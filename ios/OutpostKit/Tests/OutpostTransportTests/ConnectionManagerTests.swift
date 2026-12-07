import Foundation
import Testing
@testable import OutpostTransport

final class FakeConnection: HostConnection, @unchecked Sendable {
    let hostId: String
    private let lock = NSLock()
    private var reason: CloseReason?
    private var waiters: [CheckedContinuation<CloseReason, Never>] = []
    var answer: @Sendable (String) throws -> JSONValue = { _ in .object([:]) }
    private(set) var calls: [String] = []

    init(hostId: String) { self.hostId = hostId }

    func call(_ method: String, _ params: JSONValue?, timeout: Duration) async throws -> JSONValue {
        lock.withLock { calls.append(method) }
        if let reason = lock.withLock({ reason }) { throw ChannelClosed(reason) }
        return try answer(method)
    }

    func notifications(_ method: String) async -> AsyncStream<JSONValue> { AsyncStream { $0.finish() } }

    func notify(_ method: String, _ params: JSONValue?) async {}

    func close() async { end(.known(.localClose)) }

    func waitForClose() async -> CloseReason {
        await withCheckedContinuation { c in
            lock.withLock {
                if let reason { c.resume(returning: reason) } else { waiters.append(c) }
            }
        }
    }

    var closeReason: CloseReason? { lock.withLock { reason } }

    func end(_ r: CloseReason) {
        let pending: [CheckedContinuation<CloseReason, Never>] = lock.withLock {
            guard reason == nil else { return [] }
            reason = r
            defer { waiters = [] }
            return waiters
        }
        pending.forEach { $0.resume(returning: r) }
    }
}

final class Harness: @unchecked Sendable {
    let lock = NSLock()
    var hosts: [RelayHost] = [Harness.host()]
    var opens: [OpenRequest] = []
    var openResult: @Sendable (OpenRequest) throws -> FakeConnection
    var waits: [Duration] = []
    var connections: [FakeConnection] = []
    var idToken: @Sendable () throws -> String = { "token" }
    let pins: PinStore
    let store = MemoryStore()

    static let key = String(repeating: "ab", count: 32)

    static func host(online: Bool = true, key: String? = Harness.key, name: String? = "studio") -> RelayHost {
        RelayHost(hostId: "h1", name: name, os: nil, arch: nil, agentVersion: nil, enrolledAt: "2026-12-01T00:00:00Z",
                  online: online, connectedAt: nil, hostKey: online ? key : nil)
    }

    init() {
        pins = PinStore(store: store)
        openResult = { FakeConnection(hostId: $0.hostId) }
    }

    func manager() -> ConnectionManager {
        ConnectionManager(
            relay: FakeRelay(harness: self), identity: Identity(), pins: pins,
            identityToken: { try self.lock.withLock { self.idToken }() },
            open: { request in
                let conn = try self.lock.withLock { () throws -> FakeConnection in
                    self.opens.append(request)
                    let conn = try self.openResult(request)
                    self.connections.append(conn)
                    return conn
                }
                return conn
            },
            sleep: { duration in
                self.lock.withLock { self.waits.append(duration) }
                // Back-off waits return at once; the long watchers and polls never fire on their own.
                if duration >= .seconds(30) || duration == .seconds(5) && ConnectionManager.waits.firstIndex(of: duration) == nil {
                    try await Task.sleep(for: .seconds(3600))
                }
            }
        )
    }

    var patterns: [NoisePattern] { lock.withLock { opens.map(\.pattern) } }
}

struct FakeRelay: RelayClient {
    let harness: Harness
    func hosts() async throws -> [RelayHost] { harness.lock.withLock { harness.hosts } }
    func ticket() async throws -> String { "ticket" }
}

/// Collects toasts until `until` matches one.
func toasts(_ manager: ConnectionManager, until: @escaping (Toast) -> Bool) async -> [Toast] {
    var seen: [Toast] = []
    for await event in manager.toasts {
        if case .show(let toast) = event {
            seen.append(toast)
            if until(toast) { break }
        }
    }
    return seen
}

struct ConnectionManagerTests {
    @Test func firstContactIsIKThenPins() async throws {
        let h = Harness()
        let conn = try await h.manager().connect("h1")
        #expect(h.patterns == [.ik])
        #expect((conn as! FakeConnection).calls == ["auth.token"])
        let pin = try #require(try await h.pins.pin(for: "h1"))
        #expect(pin.hostKey == Harness.key)
        #expect(pin.name == "studio")
    }

    @Test func aPinnedMachineIsKK() async throws {
        let h = Harness()
        _ = try await h.manager().connect("h1")
        _ = try await h.manager().connect("h1")
        #expect(h.patterns == [.ik, .kk])
    }

    @Test func connectIsShared() async throws {
        let h = Harness()
        let m = h.manager()
        async let a = m.connect("h1")
        async let b = m.connect("h1")
        let (x, y) = try await (a, b)
        #expect(x === y)
        #expect(h.patterns.count == 1)
    }

    @Test func aChangedKeyFailsWithoutOpeningASocket() async throws {
        let h = Harness()
        try await h.pins.pin(PinnedHost(hostId: "h1", hostKey: String(repeating: "cd", count: 32), name: "", pairedAt: "x"))
        await #expect(throws: ChannelClosed(.known(.hostKeyChanged))) { try await h.manager().connect("h1") }
        #expect(h.patterns.isEmpty)
    }

    @Test func acceptingANewKeyRedialsWithIK() async throws {
        let h = Harness()
        try await h.pins.pin(PinnedHost(hostId: "h1", hostKey: String(repeating: "cd", count: 32), name: "", pairedAt: "x"))
        _ = try await h.manager().acceptNewKey("h1")
        #expect(h.patterns == [.ik])
        #expect(try await h.pins.pin(for: "h1")?.hostKey == Harness.key)
        #expect(try await h.pins.pin(for: "h1")?.pairedAt != "x")
    }

    @Test func aForgottenClientFallsBackToIKAndKeepsPairedAt() async throws {
        let h = Harness()
        try await h.pins.pin(PinnedHost(hostId: "h1", hostKey: Harness.key, name: "old", pairedAt: "first"))
        h.openResult = { request in
            if request.pattern == .kk { throw ChannelClosed(.known(.unknownClient)) }
            return FakeConnection(hostId: request.hostId)
        }
        _ = try await h.manager().connect("h1")
        #expect(h.patterns == [.kk, .ik])
        #expect(try await h.pins.pin(for: "h1")?.pairedAt == "first")
    }

    @Test func notListedIsNotYoursAndOfflineIsHostOffline() async throws {
        let h = Harness()
        await #expect(throws: ChannelClosed(.known(.notYours))) { try await h.manager().connect("other") }
        h.hosts = [Harness.host(online: false)]
        await #expect(throws: ChannelClosed(.known(.hostOffline))) { try await h.manager().connect("h1") }
        h.hosts = [Harness.host(online: true, key: nil)]
        await #expect(throws: ChannelClosed(.known(.hostOffline))) { try await h.manager().connect("h1") }
    }

    @Test func aRefusedSignInIsNotTrusted() async throws {
        let h = Harness()
        h.openResult = { request in
            let conn = FakeConnection(hostId: request.hostId)
            conn.answer = { _ in throw RpcError(code: 403, message: "the sign-in token is not valid", data: nil) }
            return conn
        }
        await #expect(throws: ChannelClosed(.known(.notTrusted))) { try await h.manager().connect("h1") }
        #expect(try await h.pins.pin(for: "h1") == nil)
    }

    @Test func pinsForMachinesNoLongerListedSurvive() async throws {
        let h = Harness()
        try await h.pins.pin(PinnedHost(hostId: "gone", hostKey: Harness.key, name: "", pairedAt: "x"))
        _ = try await h.manager().fetchHosts()
        #expect(try await h.pins.pin(for: "gone")?.hostKey == Harness.key)
    }

    @Test func hostIdsOver128BytesAreDropped() async throws {
        let h = Harness()
        let long = RelayHost(hostId: String(repeating: "x", count: 129), name: nil, os: nil, arch: nil, agentVersion: nil,
                             enrolledAt: "2026-12-01T00:00:00Z", online: true, connectedAt: nil, hostKey: Harness.key)
        h.hosts = [Harness.host(), long]
        #expect(try await h.manager().fetchHosts().map(\.hostId) == ["h1"])
    }

    @Test func aMachineThatGoesOfflineWaitsQuietlyUntilItIsBack() async throws {
        let h = Harness()
        let m = h.manager()
        var back = m.back.makeAsyncIterator()
        let conn = try await m.connect("h1") as! FakeConnection
        _ = await back.next()
        h.hosts = [Harness.host(online: false)]
        conn.end(.known(.hostGone))
        var shown: [Toast] = []
        for await event in m.toasts {
            if case .show(let toast) = event { shown.append(toast) } else { break }
        }
        #expect(shown.isEmpty)
        #expect(h.lock.withLock { h.opens.count } == 1)
        #expect(!h.lock.withLock { h.waits }.contains { ConnectionManager.waits.contains($0) })

        h.hosts = [Harness.host(online: true)]
        await m.wake()
        #expect(await back.next() == "h1")
    }

    @Test func aMachineThatStaysUnreachableIsTriedFiveTimesThenGivenUp() async throws {
        let h = Harness()
        let m = h.manager()
        let conn = try await m.connect("h1") as! FakeConnection
        h.lock.withLock { h.openResult = { _ in throw ChannelClosed(.error("timed out")) } }
        conn.end(.known(.hostGone))
        let seen = await toasts(m) { $0.action != nil }
        let gaveUp = try #require(seen.last)
        #expect(gaveUp.title == "Could not reconnect to studio")
        #expect(gaveUp.action == .retry(hostId: "h1"))
        #expect(gaveUp.duration == nil)
        #expect(seen.contains { $0.title == "Reconnecting to studio…" && $0.trailing == "Try 5 of 5" })
        let backoff = h.lock.withLock { h.waits.filter { ConnectionManager.waits.contains($0) } }
        #expect(backoff == ConnectionManager.waits)
    }

    @Test func aFinalReasonStopsRecoveryWithAnEightSecondToast() async throws {
        let h = Harness()
        let m = h.manager()
        let conn = try await m.connect("h1") as! FakeConnection
        h.hosts = [Harness.host(online: true, key: String(repeating: "cd", count: 32))]
        conn.end(.known(.hostGone))
        let seen = await toasts(m) { $0.kind == .error }
        #expect(seen.last?.title == CloseReason.known(.hostKeyChanged).message)
        #expect(seen.last?.duration == .seconds(8))
    }

    @Test func aMovedPathReconnectsAtOnceAndSaysNothing() async throws {
        let h = Harness()
        let m = h.manager()
        var back = m.back.makeAsyncIterator()
        let first = try await m.connect("h1") as! FakeConnection
        _ = await back.next()
        h.lock.withLock {
            h.openResult = { request in
                if h.opens.count <= 3 { throw ChannelClosed(.error("503")) }
                return FakeConnection(hostId: request.hostId)
            }
        }
        first.end(.known(.relayMoved))
        #expect(await back.next() == "h1")
        let waits = h.lock.withLock { h.waits }
        #expect(waits.filter(ConnectionManager.quietWaits.contains) == ConnectionManager.quietWaits)
        #expect(!waits.contains(ConnectionManager.firstToastGrace))

        let second = try await m.connect("h1") as! FakeConnection
        h.lock.withLock { h.openResult = { _ in throw ChannelClosed(.error("timed out")) } }
        second.end(.known(.hostGone))
        let seen = await toasts(m) { $0.action != nil }
        #expect(!seen.contains { $0.title == "Reconnected to studio" })
        #expect(!seen.contains { $0.id == ConnectionManager.relayToastId })
    }

    @Test func aMoveThatDoesNotComeBackBecomesAnOrdinaryDrop() async throws {
        let h = Harness()
        let m = h.manager()
        let conn = try await m.connect("h1") as! FakeConnection
        h.lock.withLock { h.openResult = { _ in throw ChannelClosed(.error("timed out")) } }
        conn.end(.known(.relayMoved))
        let seen = await toasts(m) { $0.action != nil }
        #expect(seen.contains { $0.trailing == "Try 5 of 5" })
        #expect(seen.last?.title == "Could not reconnect to studio")
    }

    @Test func aRefusedTokenIsNotOfferedAgainUntilItChanges() async throws {
        let h = Harness()
        h.openResult = { request in
            let conn = FakeConnection(hostId: request.hostId)
            conn.answer = { _ in throw RpcError(code: 403, message: "not trusted") }
            return conn
        }
        let m = h.manager()
        await #expect(throws: ChannelClosed(.known(.notTrusted))) { try await m.connect("h1") }
        await #expect(throws: ChannelClosed(.known(.notTrusted))) { try await m.connect("h1") }
        #expect(h.patterns == [.ik])
        h.lock.withLock { h.idToken = { "fresh" } }
        await #expect(throws: ChannelClosed(.known(.notTrusted))) { try await m.connect("h1") }
        #expect(h.patterns == [.ik, .ik])
    }

    @Test func aTokenTooOldToPairOpensNothing() async throws {
        let h = Harness()
        h.idToken = { throw ChannelClosed(.known(.signInToPair)) }
        let m = h.manager()
        await #expect(throws: ChannelClosed(.known(.signInToPair))) { try await m.connect("h1") }
        #expect(h.patterns.isEmpty)
        #expect(CloseReason.known(.signInToPair).isFinal)
    }

    @Test func aLocalCloseDoesNotRecover() async throws {
        let h = Harness()
        let m = h.manager()
        let conn = try await m.connect("h1")
        await conn.close()
        _ = try await m.connect("h1")
        #expect(h.patterns == [.ik, .kk])
    }

    @Test func signingOutClosesEveryChannelAndStopsDialling() async throws {
        let h = Harness()
        let m = h.manager()
        let conn = try await m.connect("h1")
        await m.end()
        #expect(await conn.closeReason == .known(.localClose))
        await #expect(throws: ChannelClosed.self) { try await m.connect("h1") }
        #expect(h.patterns == [.ik])
    }

    @Test func aRelayOutageShowsOneToastAndRecoversWhenItAnswers() async throws {
        let h = Harness()
        let m = h.manager()
        let failing = FailingRelay(harness: h)
        let manager = ConnectionManager(relay: failing, identity: Identity(), pins: h.pins, identityToken: { "t" },
                                        open: { FakeConnection(hostId: $0.hostId) }, sleep: { _ in try await Task.sleep(for: .seconds(3600)) })
        failing.down = true
        _ = try? await manager.fetchHosts()
        failing.down = false
        _ = try await manager.fetchHosts()
        var events: [ToastEvent] = []
        for await event in manager.toasts {
            events.append(event)
            if events.count == 2 { break }
        }
        #expect(events.first == .show(Toast(id: "outpost-connection", kind: .loading, title: "Reconnecting to Outpost…")))
        #expect(events.last == .show(Toast(id: "outpost-connection", kind: .success, title: "Reconnected to Outpost", duration: .seconds(2))))
        _ = m
    }
}

extension ConnectionManagerTests {
    static func machines(_ ids: [String]) -> [RelayHost] {
        ids.map { RelayHost(hostId: $0, name: $0, os: nil, arch: nil, agentVersion: nil, enrolledAt: "2026-12-01T00:00:00Z",
                            online: true, connectedAt: nil, hostKey: Harness.key) }
    }

    @Test func aSharedSocketDropShowsOneOutpostToastAndNoMachine() async throws {
        let h = Harness()
        h.hosts = Self.machines(["h1", "h2", "h3"])
        let gate = Gate()
        let m = ConnectionManager(relay: FakeRelay(harness: h), identity: Identity(), pins: h.pins, identityToken: { "t" },
                                  open: { request in
                                      await gate.pass()
                                      return FakeConnection(hostId: request.hostId)
                                  })
        let open = [try await m.connect("h1"), try await m.connect("h2"), try await m.connect("h3")]
        await gate.close()
        open.forEach { ($0 as! FakeConnection).end(.known(.sharedSocketClosed)) }

        var seen: [Toast] = []
        for await event in m.toasts {
            guard case .show(let toast) = event else { continue }
            seen.append(toast)
            if toast.kind == .loading { await gate.open() }
            if toast.kind == .success { break }
        }
        #expect(seen == [
            Toast(id: ConnectionManager.relayToastId, kind: .loading, title: "Reconnecting to Outpost…"),
            Toast(id: ConnectionManager.relayToastId, kind: .success, title: "Reconnected to Outpost", duration: .seconds(2)),
        ])
        for id in ["h1", "h2", "h3"] {
            let conn = try await m.connect(id)
            #expect(await conn.closeReason == nil)
        }
    }

    @Test(arguments: [CloseReason.Known.hostGone, .socketClosed])
    func aMachineThatComesBackWhileOutpostIsUpNamesOnlyThatMachine(_ reason: CloseReason.Known) async throws {
        let h = Harness()
        let m = h.manager()
        let conn = try await m.connect("h1") as! FakeConnection
        h.lock.withLock {
            h.openResult = { request in
                if h.opens.count == 2 { throw ChannelClosed(.error("timed out")) }
                return FakeConnection(hostId: request.hostId)
            }
        }
        conn.end(.known(reason))
        let seen = await toasts(m) { $0.kind == .success }
        #expect(seen.last?.title == "Reconnected to studio")
        #expect(!seen.contains { $0.id == ConnectionManager.relayToastId })
    }

    @Test func aSharedSocketDropThatNeverComesBackDoesNotSayReconnected() async throws {
        let h = Harness()
        let m = h.manager()
        let conn = try await m.connect("h1") as! FakeConnection
        h.lock.withLock { h.openResult = { _ in throw ChannelClosed(.error("timed out")) } }
        conn.end(.known(.sharedSocketClosed))
        let seen = await toasts(m) { $0.action != nil }
        #expect(seen.last?.title == "Could not reconnect to studio")
        #expect(!seen.contains { $0.title == "Reconnected to Outpost" || $0.title == "Reconnecting to studio…" })
    }
}

/// Holds dials while closed.
actor Gate {
    private var isOpen = true
    private var waiting: [CheckedContinuation<Void, Never>] = []

    func pass() async {
        if isOpen { return }
        await withCheckedContinuation { waiting.append($0) }
    }

    func close() { isOpen = false }

    func open() {
        isOpen = true
        waiting.forEach { $0.resume() }
        waiting = []
    }
}

final class FailingRelay: RelayClient, @unchecked Sendable {
    let harness: Harness
    private let lock = NSLock()
    private var _down = false
    var down: Bool {
        get { lock.withLock { _down } }
        set { lock.withLock { _down = newValue } }
    }
    init(harness: Harness) { self.harness = harness }
    func hosts() async throws -> [RelayHost] {
        if down { throw URLError(.cannotConnectToHost) }
        return harness.lock.withLock { harness.hosts }
    }
    func ticket() async throws -> String { "t" }
}
