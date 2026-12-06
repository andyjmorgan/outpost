import Foundation

/// The ticket was refused before the upgrade (HTTP 401). The caller fetches a new ticket and retries once.
public struct TicketRefused: Error, Equatable, Sendable {}

/// One WebSocket, one Noise session, JSON-RPC on top. Sealing and sending are serialised by the actor,
/// so wire order always equals nonce order.
public actor HostChannel {
    public let hostId: String

    private let socket: FrameSocket
    private var tx: CipherState
    private var rx: CipherState
    private var encoder = RecordEncoder()
    private var assembler = RecordAssembler()

    private var pending: [String: CheckedContinuation<JSONValue, Error>] = [:]
    private var subscribers: [String: [UUID: AsyncStream<JSONValue>.Continuation]] = [:]
    private var sinks: [Int: AsyncThrowingStream<Data, Error>.Continuation] = [:]
    private var early: [Int: EarlyStream] = [:]
    private var closeWaiters: [CheckedContinuation<CloseReason, Never>] = []
    private var receiveLoop: Task<Void, Never>?

    public private(set) var closeReason: CloseReason?

    private struct EarlyStream {
        var data: [Data] = []
        var error: String?
        var ended = false
    }

    init(hostId: String, socket: FrameSocket, keys: NoiseInitiator.Result) {
        self.hostId = hostId
        self.socket = socket
        tx = keys.send
        rx = keys.receive
    }

    // MARK: Opening

    public static func open(server: URL, hostId: String, hostKey: Data, identity: Identity,
                            pattern: NoisePattern, ticket: String) async throws -> HostChannel {
        let socket = URLSessionFrameSocket(url: try connectURL(server: server, hostId: hostId, ticket: ticket))
        do {
            return try await open(socket: socket, hostId: hostId, hostKey: hostKey, identity: identity, pattern: pattern)
        } catch {
            socket.close()
            throw error
        }
    }

    static func open(socket: FrameSocket, hostId: String, hostKey: Data, identity: Identity,
                     pattern: NoisePattern) async throws -> HostChannel {
        var initiator = try NoiseInitiator(
            pattern: pattern,
            identity: identity,
            remoteStatic: hostKey,
            prologue: try Prologue.make(pattern: pattern, hostId: hostId, clientId: identity.clientId)
        )
        return try await open(socket: socket, hostId: hostId, clientId: identity.clientId, initiator: &initiator)
    }

    /// The handshake is computed before the Open frame goes out, since the host's 10 s timer starts there.
    static func open(socket: FrameSocket, hostId: String, clientId: String,
                     initiator: inout NoiseInitiator) async throws -> HostChannel {
        let message1: Data
        do { message1 = try initiator.writeMessage1() } catch { throw ChannelClosed(.known(.hostKeyMismatch)) }
        let openJSON = try JSONSerialization.data(
            withJSONObject: ["v": 1, "clientId": clientId, "pattern": initiator.pattern.rawValue],
            options: [.sortedKeys]
        )
        let reply: Data
        do {
            try await socket.send(Data([FrameKind.open.rawValue]) + openJSON)
            try await socket.send(Data([FrameKind.handshake.rawValue]) + message1)
            reply = try await socket.receive()
        } catch let ended as SocketEnded {
            if ended.httpStatus == 401 { throw TicketRefused() }
            throw ChannelClosed(.known(.hostOffline))
        }
        guard let kind = reply.first else { throw ChannelClosed(.known(.protocolError)) }
        if kind == FrameKind.close.rawValue { throw ChannelClosed(Self.reason(fromClosePayload: reply.dropFirst())) }
        guard kind == FrameKind.handshake.rawValue else { throw ChannelClosed(.known(.protocolError)) }
        let keys: NoiseInitiator.Result
        do { keys = try initiator.readMessage2(Data(reply.dropFirst())) } catch {
            throw ChannelClosed(.known(.hostKeyMismatch))
        }
        let channel = HostChannel(hostId: hostId, socket: socket, keys: keys)
        await channel.startReceiving()
        return channel
    }

    static func connectURL(server: URL, hostId: String, ticket: String) throws -> URL {
        guard var c = URLComponents(url: server, resolvingAgainstBaseURL: false) else {
            throw URLError(.badURL)
        }
        c.scheme = c.scheme == "http" ? "ws" : "wss"
        c.path = "/api/v1/clients/connect"
        // Go reads '+' in a query as a space, so encode everything but the unreserved set.
        let unreserved = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")
        func encode(_ s: String) -> String { s.addingPercentEncoding(withAllowedCharacters: unreserved) ?? s }
        c.percentEncodedQueryItems = [
            URLQueryItem(name: "host", value: encode(hostId)),
            URLQueryItem(name: "ticket", value: encode(ticket)),
        ]
        guard let url = c.url else { throw URLError(.badURL) }
        return url
    }

    static func reason(fromClosePayload payload: Data) -> CloseReason {
        payload.isEmpty ? .known(.closed) : CloseReason(code: String(decoding: payload, as: UTF8.self))
    }

    // MARK: Calls and notifications

    public func call(_ method: String, _ params: JSONValue? = nil, timeout: Duration = .seconds(30)) async throws -> JSONValue {
        if let closeReason { throw ChannelClosed(closeReason) }
        let id = "\(method):\(UUID().uuidString.lowercased())"
        var envelope: [String: JSONValue] = ["jsonrpc": .string("2.0"), "id": .string(id), "method": .string(method)]
        if let params { envelope["params"] = params }
        let message = try JSONEncoder().encode(JSONValue.object(envelope))

        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { continuation in
                pending[id] = continuation
                Task { await self.expire(id, method: method, after: timeout) }
                do {
                    try send(message)
                } catch {
                    resolve(id, .failure(error))
                }
            }
        } onCancel: {
            Task { await self.resolve(id, .failure(CancellationError())) }
        }
    }

    public func call<P: Encodable, R: Decodable>(_ method: String, _ params: P, as: R.Type = R.self,
                                                 timeout: Duration = .seconds(30)) async throws -> R {
        let value = try JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(params))
        return try await call(method, value, timeout: timeout).decode(R.self)
    }

    public func notify(_ method: String, _ params: JSONValue? = nil) {
        guard closeReason == nil else { return }
        var envelope: [String: JSONValue] = ["jsonrpc": .string("2.0"), "method": .string(method)]
        if let params { envelope["params"] = params }
        try? send(try JSONEncoder().encode(JSONValue.object(envelope)))
    }

    /// Notifications named `method`, in arrival order, until the channel closes.
    public func notifications(_ method: String) -> AsyncStream<JSONValue> {
        let id = UUID()
        let (stream, continuation) = AsyncStream<JSONValue>.makeStream()
        if closeReason != nil {
            continuation.finish()
            return stream
        }
        subscribers[method, default: [:]][id] = continuation
        continuation.onTermination = { _ in Task { await self.unsubscribe(method, id) } }
        return stream
    }

    private func unsubscribe(_ method: String, _ id: UUID) {
        subscribers[method]?[id] = nil
    }

    // MARK: Byte streams

    /// Bytes of a host stream. Ends on `stream.eof` or when the channel ends; throws on `stream.error`.
    public func readStream(_ channel: Int) -> AsyncThrowingStream<Data, Error> {
        let (stream, continuation) = AsyncThrowingStream<Data, Error>.makeStream()
        if let buffered = early.removeValue(forKey: channel) {
            buffered.data.forEach { continuation.yield($0) }
            if let message = buffered.error { continuation.finish(throwing: StreamError(message: message)); return stream }
            if buffered.ended { continuation.finish(); return stream }
        }
        if closeReason != nil {
            continuation.finish()
            return stream
        }
        sinks[channel] = continuation
        continuation.onTermination = { _ in Task { await self.dropSink(channel) } }
        return stream
    }

    private func dropSink(_ channel: Int) {
        sinks[channel] = nil
    }

    /// Sends `bytes` from `offset` in parts of at most 64 KiB, and returns the next offset.
    public func writeStream(_ channel: Int, offset: Int, _ bytes: Data) -> Int {
        var at = offset
        var index = bytes.startIndex
        while index < bytes.endIndex {
            let end = min(index + Self.streamChunk, bytes.endIndex)
            notify("stream.data", .object([
                "channel": .number(Double(channel)),
                "offset": .number(Double(at)),
                "data": .string(bytes[index..<end].base64EncodedString()),
            ]))
            at += end - index
            index = end
        }
        return at
    }

    static let streamChunk = 65_536

    // MARK: Closing

    public func close() {
        guard closeReason == nil else { return }
        let socket = socket
        Task {
            try? await socket.send(Data([FrameKind.close.rawValue]))
            socket.close()
        }
        fail(.known(.localClose))
    }

    /// Returns the close reason once the channel has ended.
    public func waitForClose() async -> CloseReason {
        if let closeReason { return closeReason }
        return await withCheckedContinuation { closeWaiters.append($0) }
    }

    // MARK: Internals

    func sendRawFrameForTests(_ frame: Data) async throws {
        try await socket.send(frame)
    }

    func sendMessageForTests(_ message: Data) throws {
        try send(message)
    }

    private func send(_ message: Data) throws {
        let records = try encoder.records(for: message)
        let frames = try records.map { Data([FrameKind.transport.rawValue]) + (try tx.seal($0)) }
        let socket = socket
        // Records are sealed here, in actor order; the socket keeps send order.
        sendQueue = sendQueue.map { previous in
            Task {
                await previous.value
                for frame in frames { try? await socket.send(frame) }
            }
        } ?? Task {
            for frame in frames { try? await socket.send(frame) }
        }
    }

    private var sendQueue: Task<Void, Never>?

    func startReceiving() {
        let socket = socket
        receiveLoop = Task {
            while true {
                let frame: Data
                do { frame = try await socket.receive() } catch {
                    self.fail(.known(.socketClosed))
                    return
                }
                let keepGoing = self.handle(frame)
                if !keepGoing { return }
            }
        }
    }

    private func handle(_ frame: Data) -> Bool {
        guard closeReason == nil else { return false }
        guard let kind = frame.first else { return true }
        switch kind {
        case FrameKind.close.rawValue:
            fail(Self.reason(fromClosePayload: frame.dropFirst()))
            socket.close()
            return false
        case FrameKind.transport.rawValue:
            do {
                let record = try rx.open(Data(frame.dropFirst()))
                if let message = try assembler.accept(record) { dispatch(message) }
                return true
            } catch let error as TransportError {
                fail(error == .decryptFailed ? .known(.decryptFailed) : .known(.protocolError))
            } catch {
                fail(.known(.protocolError))
            }
            socket.close()
            return false
        default:
            fail(.known(.protocolError))
            socket.close()
            return false
        }
    }

    private func dispatch(_ message: Data) {
        guard case .object(let envelope)? = try? JSONDecoder().decode(JSONValue.self, from: message) else {
            return
        }
        if let method = envelope["method"]?.stringValue {
            deliver(method, envelope["params"] ?? .null)
            return
        }
        guard let id = envelope["id"]?.stringValue else { return }
        if case .object(let error)? = envelope["error"] {
            resolve(id, .failure(RpcError(
                code: error["code"]?.intValue ?? 0,
                message: error["message"]?.stringValue ?? "",
                data: error["data"]
            )))
        } else {
            resolve(id, .success(envelope["result"] ?? .null))
        }
    }

    private func deliver(_ method: String, _ params: JSONValue) {
        switch method {
        case "stream.data":
            guard let channel = params["channel"]?.intValue, let offset = params["offset"]?.intValue,
                  let encoded = params["data"]?.stringValue, let bytes = Data(base64Encoded: encoded) else { return }
            if let sink = sinks[channel] { sink.yield(bytes) } else { early[channel, default: EarlyStream()].data.append(bytes) }
            notify("stream.ack", .object(["channel": .number(Double(channel)), "offset": .number(Double(offset + bytes.count))]))
        case "stream.eof":
            guard let channel = params["channel"]?.intValue else { return }
            if let sink = sinks.removeValue(forKey: channel) { sink.finish() } else { early[channel, default: EarlyStream()].ended = true }
        case "stream.error":
            guard let channel = params["channel"]?.intValue else { return }
            let message = params["message"]?.stringValue ?? "stream failed"
            if let sink = sinks.removeValue(forKey: channel) {
                sink.finish(throwing: StreamError(message: message))
            } else {
                early[channel, default: EarlyStream()].error = message
            }
        case "stream.ack":
            break
        default:
            subscribers[method]?.values.forEach { $0.yield(params) }
        }
    }

    private func resolve(_ id: String, _ result: Result<JSONValue, Error>) {
        pending.removeValue(forKey: id)?.resume(with: result)
    }

    private func expire(_ id: String, method: String, after timeout: Duration) async {
        try? await Task.sleep(for: timeout)
        resolve(id, .failure(CallTimedOut(method: method)))
    }

    private func fail(_ reason: CloseReason) {
        guard closeReason == nil else { return }
        closeReason = reason
        let calls = pending
        pending = [:]
        calls.values.forEach { $0.resume(throwing: ChannelClosed(reason)) }
        subscribers.values.forEach { $0.values.forEach { $0.finish() } }
        subscribers = [:]
        sinks.values.forEach { $0.finish() }
        sinks = [:]
        closeWaiters.forEach { $0.resume(returning: reason) }
        closeWaiters = []
    }
}

public struct StreamError: Error, Equatable, Sendable {
    public let message: String
}
