import Foundation
import os

public extension Notification.Name {
    /// The relay said the account's groups changed (relay.groups), or a socket opened after an earlier one and may have
    /// missed that. Whoever shows the groups reads them again.
    static let outpostGroupsChanged = Notification.Name("OutpostGroupsChanged")
}

// The client socket (API v2, docs/contract.md section 14): one WebSocket to the relay, one channel on
// it per machine. A channel is a FrameSocket, which is what HostChannel speaks to.

enum MuxMessage: Sendable, Equatable {
    case binary(Data)
    case text(String)
}

/// The shared socket, text and binary. A protocol so the mux can be driven by a fake in tests.
protocol MuxSocket: Sendable {
    func send(_ message: MuxMessage) async throws
    /// Throws `SocketEnded` when the socket ends.
    func receive() async throws -> MuxMessage
    func close()
    /// The WebSocket close code, once the socket has closed.
    var closeCode: Int? { get }
}

final class URLSessionMuxSocket: MuxSocket, @unchecked Sendable {
    private let task: URLSessionWebSocketTask

    static let session: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        config.waitsForConnectivity = false
        config.timeoutIntervalForRequest = 15
        return URLSession(configuration: config)
    }()

    init(url: URL) {
        var request = URLRequest(url: url)
        request.setValue("ios", forHTTPHeaderField: "X-Outpost-Client")
        task = Self.session.webSocketTask(with: request)
        task.maximumMessageSize = RelayMux.maxFrame + 4
        task.resume()
    }

    func send(_ message: MuxMessage) async throws {
        do {
            switch message {
            case .binary(let data): try await task.send(.data(data))
            case .text(let text): try await task.send(.string(text))
            }
        } catch {
            throw SocketEnded(httpStatus: status)
        }
    }

    func receive() async throws -> MuxMessage {
        let message: URLSessionWebSocketTask.Message
        do { message = try await task.receive() } catch { throw SocketEnded(httpStatus: status) }
        switch message {
        case .data(let data): return .binary(data)
        case .string(let text): return .text(text)
        @unknown default: return .text("")
        }
    }

    func close() {
        task.cancel(with: .normalClosure, reason: nil)
    }

    var closeCode: Int? {
        task.closeCode == .invalid ? nil : task.closeCode.rawValue
    }

    private var status: Int? {
        guard let http = task.response as? HTTPURLResponse, http.statusCode != 101 else { return nil }
        return http.statusCode
    }
}

/// Frames for one channel, in order, for its single reader.
actor MuxInbox {
    private var frames: [Data] = []
    private var waiter: CheckedContinuation<Data, Error>?
    private var ended = false
    private(set) var heard = false

    func push(_ frame: Data) {
        heard = true
        if let waiter {
            self.waiter = nil
            waiter.resume(returning: frame)
        } else {
            frames.append(frame)
        }
    }

    func end() {
        ended = true
        waiter?.resume(throwing: SocketEnded(httpStatus: nil))
        waiter = nil
    }

    func next() async throws -> Data {
        if !frames.isEmpty { return frames.removeFirst() }
        if ended { throw SocketEnded(httpStatus: nil) }
        return try await withCheckedThrowingContinuation { waiter = $0 }
    }
}

final class MuxChannel: FrameSocket, @unchecked Sendable {
    let number: UInt32
    let inbox = MuxInbox()
    private let mux: RelayMux
    private let sentClose = OSAllocatedUnfairLock(initialState: false)

    init(number: UInt32, mux: RelayMux) {
        self.number = number
        self.mux = mux
    }

    func send(_ frame: Data) async throws {
        if frame.first == FrameKind.close.rawValue { sentClose.withLock { $0 = true } }
        try await mux.send(number, frame)
    }

    func receive() async throws -> Data {
        try await inbox.next()
    }

    func close() {
        let saidSo = sentClose.withLock { $0 }
        Task { await mux.release(number, sendClose: !saidSo) }
    }
}

/// One v2 socket. Channels are numbered upwards and never reused; the relay closes the socket otherwise.
actor RelayMux {
    static let maxFrame = 1_048_576
    static let dialKind: UInt8 = 5

    private let socket: MuxSocket
    private var channels: [UInt32: MuxChannel] = [:]
    private var next: UInt32 = 1
    private var maxChannels = 64
    private var pings: [Int: CheckedContinuation<Bool, Never>] = [:]
    private var nextPing = 1
    private var onEnd: (@Sendable (RelayMux) async -> Void)?

    /// Asked to move, or a dial on it was refused with relay_moved: no new dials here.
    private(set) var moving = false
    private(set) var ended = false

    init(socket: MuxSocket) {
        self.socket = socket
    }

    /// Reads `relay.hello` before anything is dialled. Throws `SocketEnded` if the upgrade failed.
    func start(helloWithin: Duration = .seconds(10), onEnd: @escaping @Sendable (RelayMux) async -> Void) async throws {
        self.onEnd = onEnd
        let socket = socket
        let hello = try await withThrowingTaskGroup(of: MuxMessage?.self) { group in
            group.addTask { try await socket.receive() }
            group.addTask { try await Task.sleep(for: helloWithin); return nil }
            defer { group.cancelAll() }
            return try await group.next() ?? nil
        }
        guard case .text(let text)? = hello, Self.method(of: text) == "relay.hello" else {
            socket.close()
            throw SocketEnded(httpStatus: nil)
        }
        if case .object(let params)? = Self.envelope(text)?["params"], let max = params["maxChannels"]?.intValue, max > 0 {
            maxChannels = max
        }
        Task { await self.receiveLoop() }
    }

    var usable: Bool { !ended && !moving && channels.count < maxChannels }

    func dial(_ hostId: String) async throws -> MuxChannel {
        guard !ended else { throw SocketEnded(httpStatus: nil) }
        let number = next
        next += 1
        let channel = MuxChannel(number: number, mux: self)
        channels[number] = channel
        let payload = try JSONSerialization.data(withJSONObject: ["host": hostId])
        try await send(number, Data([Self.dialKind]) + payload)
        return channel
    }

    func send(_ number: UInt32, _ frame: Data) async throws {
        guard !ended, channels[number] != nil else { throw SocketEnded(httpStatus: nil) }
        try await socket.send(.binary(Self.prefix(number) + frame))
    }

    /// The client is done with a channel. Its close frame goes out unless HostChannel already sent one.
    func release(_ number: UInt32, sendClose: Bool) async {
        guard let channel = channels.removeValue(forKey: number) else { return }
        await channel.inbox.end()
        if sendClose, !ended { try? await socket.send(.binary(Self.prefix(number) + Data([FrameKind.close.rawValue]))) }
        if moving, channels.isEmpty { await fail() }
    }

    /// True if the relay answers within `timeout`.
    func ping(timeout: Duration = .seconds(4)) async -> Bool {
        guard !ended else { return false }
        let id = nextPing
        nextPing += 1
        let text = #"{"jsonrpc":"2.0","id":\#(id),"method":"relay.ping"}"#
        let answered = await withCheckedContinuation { (continuation: CheckedContinuation<Bool, Never>) in
            pings[id] = continuation
            Task {
                do { try await socket.send(.text(text)) } catch { self.settlePing(id, false) }
            }
            Task {
                try? await Task.sleep(for: timeout)
                self.settlePing(id, false)
            }
        }
        return answered
    }

    /// Ends the socket and every channel on it. With `moved`, each channel ends as relay_moved so it is
    /// dialled again at once, quietly; otherwise as shared_socket_closed.
    func fail(moved: Bool = false) async {
        guard !ended else { return }
        ended = true
        let open = channels
        channels = [:]
        // An explicit reason, so a channel still dialling isn't taken for an offline machine.
        let reason = moved ? CloseReason.Known.relayMoved : CloseReason.Known.sharedSocketClosed
        for channel in open.values {
            await channel.inbox.push(Data([FrameKind.close.rawValue]) + Data(reason.rawValue.utf8))
            await channel.inbox.end()
        }
        pings.values.forEach { $0.resume(returning: false) }
        pings = [:]
        socket.close()
        if let onEnd { await onEnd(self) }
    }

    /// Watches a dial: an unanswered one after 8 s checks the socket, and after 30 s the machine is
    /// taken for unreachable.
    func watch(_ channel: MuxChannel, check: Duration = .seconds(8), giveUp: Duration = .seconds(30)) async {
        try? await Task.sleep(for: check)
        guard channels[channel.number] != nil, !(await channel.inbox.heard) else { return }
        if !(await ping()) {
            await fail()
            return
        }
        try? await Task.sleep(for: giveUp - check)
        guard channels[channel.number] != nil, !(await channel.inbox.heard) else { return }
        channels[channel.number] = nil
        await channel.inbox.push(Data([FrameKind.close.rawValue]) + Data(CloseReason.Known.hostGone.rawValue.utf8))
        await channel.inbox.end()
        try? await socket.send(.binary(Self.prefix(channel.number) + Data([FrameKind.close.rawValue])))
    }

    // MARK: Receiving

    private func receiveLoop() async {
        while !ended {
            let message: MuxMessage
            do { message = try await socket.receive() } catch {
                // 4411: the process stopped before the client moved; dial again at once.
                await fail(moved: socket.closeCode == 4411)
                return
            }
            switch message {
            case .binary(let data): await route(data)
            case .text(let text): await handle(text)
            }
        }
    }

    private func route(_ data: Data) async {
        guard data.count >= 5 else { return }
        let number = data.prefix(4).reduce(UInt32(0)) { $0 << 8 | UInt32($1) }
        let frame = Data(data.dropFirst(4))
        guard let channel = channels[number] else { return }
        let firstFrame = !(await channel.inbox.heard)
        await channel.inbox.push(frame)
        guard frame.first == FrameKind.close.rawValue else { return }
        channels[number] = nil
        await channel.inbox.end()
        // A dial refused with relay_moved means this process is stopping: new dials go to a new socket.
        if firstFrame, String(decoding: frame.dropFirst(), as: UTF8.self) == CloseReason.Known.relayMoved.rawValue {
            moving = true
            if channels.isEmpty { await fail() }
        }
    }

    private func handle(_ text: String) async {
        guard let envelope = Self.envelope(text) else { return }
        if envelope["method"]?.stringValue == "relay.relocate" {
            // As the web client does: give the socket up, and let each machine be dialled again on a new one.
            await fail(moved: true)
            return
        }
        if envelope["method"]?.stringValue == "relay.groups" {
            NotificationCenter.default.post(name: .outpostGroupsChanged, object: nil)
            return
        }
        if let id = envelope["id"]?.intValue { settlePing(id, envelope["error"] == nil) }
    }

    private func settlePing(_ id: Int, _ answered: Bool) {
        pings.removeValue(forKey: id)?.resume(returning: answered)
    }

    static func prefix(_ number: UInt32) -> Data {
        Data([UInt8(number >> 24 & 0xff), UInt8(number >> 16 & 0xff), UInt8(number >> 8 & 0xff), UInt8(number & 0xff)])
    }

    private static func envelope(_ text: String) -> [String: JSONValue]? {
        guard case .object(let o)? = try? JSONDecoder().decode(JSONValue.self, from: Data(text.utf8)) else { return nil }
        return o
    }

    private static func method(of text: String) -> String? {
        envelope(text)?["method"]?.stringValue
    }
}

/// What a dial asks for: a channel on the shared socket, or nil when the socket could not be opened.
protocol MuxDialer: Sendable {
    func channel(for hostId: String) async -> (any FrameSocket)?
    /// The app came back: a shared socket that no longer answers is ended, so its machines dial again.
    func check() async
}

/// Owns the current socket. A dial gets no channel after three failed tries at opening it.
actor RelayMuxPool: MuxDialer {
    private static let log = Logger(subsystem: "com.andyjmorgan.outpost", category: "relay")
    private let server: URL
    private let ticket: @Sendable () async throws -> String
    private let makeSocket: @Sendable (URL) -> MuxSocket
    private var current: RelayMux?
    private var opening: Task<RelayMux?, Never>?
    /// Sockets opened so far, so a reconnect can be told from the first.
    private var opened = 0

    init(server: URL, ticket: @escaping @Sendable () async throws -> String,
         makeSocket: @escaping @Sendable (URL) -> MuxSocket = { URLSessionMuxSocket(url: $0) }) {
        self.server = server
        self.ticket = ticket
        self.makeSocket = makeSocket
    }

    func channel(for hostId: String) async -> (any FrameSocket)? {
        guard let mux = await socket() else { return nil }
        guard let channel = try? await mux.dial(hostId) else { return nil }
        Task { await mux.watch(channel) }
        return channel
    }

    func check() async {
        guard let current else { return }
        if !(await current.ping()) { await current.fail() }
    }

    private func socket() async -> RelayMux? {
        if let current, await current.usable { return current }
        if let opening { return await opening.value }
        let task = Task { await self.openSocket() }
        opening = task
        let mux = await task.value
        opening = nil
        current = mux
        return mux
    }

    /// Three tries, each with a fresh ticket unless the relay was restarting (503 keeps the ticket).
    private func openSocket() async -> RelayMux? {
        var reuse: String?
        for _ in 0..<3 {
            let ticketValue: String
            if let reuse { ticketValue = reuse } else {
                do { ticketValue = try await ticket() } catch { return nil }
            }
            reuse = nil
            guard let url = try? Self.connectURL(server: server, ticket: ticketValue) else { return nil }
            let mux = RelayMux(socket: makeSocket(url))
            do {
                try await mux.start { [weak self] ended in await self?.ended(ended) }
                Self.log.info("relay socket open")
                opened += 1
                if opened > 1 { NotificationCenter.default.post(name: .outpostGroupsChanged, object: nil) }
                return mux
            } catch let ended as SocketEnded {
                if ended.httpStatus == 503 { reuse = ticketValue }
            } catch {}
        }
        Self.log.info("relay socket failed three times")
        return nil
    }

    private func ended(_ mux: RelayMux) {
        if current === mux { current = nil }
    }

    static func connectURL(server: URL, ticket: String) throws -> URL {
        guard var c = URLComponents(url: server, resolvingAgainstBaseURL: false) else { throw URLError(.badURL) }
        c.scheme = c.scheme == "http" ? "ws" : "wss"
        c.path = "/api/v2/clients/connect"
        let unreserved = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")
        c.percentEncodedQueryItems = [URLQueryItem(name: "ticket", value: ticket.addingPercentEncoding(withAllowedCharacters: unreserved) ?? ticket)]
        guard let url = c.url else { throw URLError(.badURL) }
        return url
    }
}
