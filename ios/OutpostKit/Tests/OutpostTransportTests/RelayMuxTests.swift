import Foundation
import Testing
@testable import OutpostTransport

/// The relay's end of a v2 socket, played by the test.
final class FakeMuxSocket: MuxSocket, @unchecked Sendable {
    private let lock = NSLock()
    private let inbox: AsyncStream<MuxMessage?>
    private let inboxContinuation: AsyncStream<MuxMessage?>.Continuation
    private let outbox: AsyncStream<MuxMessage>
    private let outboxContinuation: AsyncStream<MuxMessage>.Continuation
    private var code: Int?
    private(set) var closed = false

    init(hello: Bool = true) {
        (inbox, inboxContinuation) = AsyncStream<MuxMessage?>.makeStream()
        (outbox, outboxContinuation) = AsyncStream<MuxMessage>.makeStream()
        if hello { push(.text(#"{"jsonrpc":"2.0","method":"relay.hello","params":{"protocol":1,"maxChannels":64}}"#)) }
    }

    func send(_ message: MuxMessage) async throws {
        if lock.withLock({ closed }) { throw SocketEnded(httpStatus: nil) }
        outboxContinuation.yield(message)
    }

    func receive() async throws -> MuxMessage {
        for await message in inbox {
            guard let message else { throw SocketEnded(httpStatus: nil) }
            return message
        }
        throw SocketEnded(httpStatus: nil)
    }

    func close() { lock.withLock { closed = true } }
    var closeCode: Int? { lock.withLock { code } }

    func push(_ message: MuxMessage) { inboxContinuation.yield(message) }
    func frame(_ channel: UInt32, _ kind: UInt8, _ payload: Data = Data()) {
        push(.binary(RelayMux.prefix(channel) + Data([kind]) + payload))
    }
    func end(code: Int? = nil) {
        lock.withLock { self.code = code }
        inboxContinuation.yield(nil)
    }

    /// The next message the client sent.
    func sent() async -> MuxMessage? {
        for await message in outbox { return message }
        return nil
    }
}

private func started(_ socket: FakeMuxSocket = FakeMuxSocket()) async throws -> (RelayMux, FakeMuxSocket) {
    let mux = RelayMux(socket: socket)
    try await mux.start { _ in }
    return (mux, socket)
}

private let close = FrameKind.close.rawValue

struct RelayMuxTests {
    @Test func dialsNumberUpwardsFromOneAndNameTheMachine() async throws {
        let (mux, socket) = try await started()
        let a = try await mux.dial("a")
        let b = try await mux.dial("b")
        #expect(a.number == 1 && b.number == 2)
        #expect(await socket.sent() == .binary(RelayMux.prefix(1) + Data([5]) + Data(#"{"host":"a"}"#.utf8)))
        #expect(await socket.sent() == .binary(RelayMux.prefix(2) + Data([5]) + Data(#"{"host":"b"}"#.utf8)))
    }

    @Test func aSocketWithoutHelloIsRefused() async {
        let socket = FakeMuxSocket(hello: false)
        socket.push(.binary(Data([0, 0, 0, 1, 2])))
        await #expect(throws: SocketEnded.self) { try await RelayMux(socket: socket).start { _ in } }
    }

    @Test func framesGoToTheirChannelAndACloseEndsIt() async throws {
        let (mux, socket) = try await started()
        let a = try await mux.dial("a")
        let b = try await mux.dial("b")
        socket.frame(2, FrameKind.handshake.rawValue, Data([9]))
        socket.frame(1, close, Data("host_offline".utf8))
        socket.frame(1, FrameKind.transport.rawValue, Data([7]))
        #expect(try await b.receive() == Data([FrameKind.handshake.rawValue, 9]))
        #expect(try await a.receive() == Data([close]) + Data("host_offline".utf8))
        await #expect(throws: SocketEnded.self) { try await a.receive() }
    }

    @Test func aChannelsFramesCarryItsNumber() async throws {
        let (mux, socket) = try await started()
        let a = try await mux.dial("a")
        _ = await socket.sent()
        try await a.send(Data([FrameKind.open.rawValue, 1]))
        #expect(await socket.sent() == .binary(RelayMux.prefix(1) + Data([FrameKind.open.rawValue, 1])))
    }

    @Test func relocateEndsEveryChannelAsRelayMoved() async throws {
        let (mux, socket) = try await started()
        let a = try await mux.dial("a")
        socket.push(.text(#"{"jsonrpc":"2.0","method":"relay.relocate","params":{"withinSeconds":30}}"#))
        #expect(try await a.receive() == Data([close]) + Data("relay_moved".utf8))
        #expect(await mux.ended)
        #expect(socket.closed)
    }

    @Test func aLostSocketEndsItsChannelsAsSharedSocketClosed() async throws {
        let (mux, socket) = try await started()
        let a = try await mux.dial("a")
        socket.end(code: 1006)
        #expect(try await a.receive() == Data([close]) + Data("shared_socket_closed".utf8))
    }

    @Test func code4411SendsTheChannelsToANewSocketAtOnce() async throws {
        let (mux, socket) = try await started()
        let a = try await mux.dial("a")
        socket.end(code: 4411)
        #expect(try await a.receive() == Data([close]) + Data("relay_moved".utf8))
    }

    @Test func aDialRefusedWithRelayMovedRetiresTheSocket() async throws {
        let (mux, socket) = try await started()
        _ = try await mux.dial("keep")
        let a = try await mux.dial("a")
        socket.frame(2, close, Data("relay_moved".utf8))
        _ = try await a.receive()
        #expect(await mux.moving)
        #expect(await !mux.usable)
    }

    @Test func pingIsAnsweredOrTimesOut() async throws {
        let (mux, socket) = try await started()
        let answered = Task { await mux.ping(timeout: .seconds(2)) }
        guard case .text(let text)? = await socket.sent() else { Issue.record("no ping"); return }
        #expect(text.contains("relay.ping"))
        socket.push(.text(#"{"jsonrpc":"2.0","id":1,"result":{}}"#))
        #expect(await answered.value)
        #expect(await !mux.ping(timeout: .milliseconds(50)))
    }

    @Test func aCallRoundTripsOverAChannel() async throws {
        let (mux, socket) = try await started()
        let socketChannel = try await mux.dial("h")
        _ = await socket.sent()
        let keys = NoiseInitiator.Result(send: CipherState(key: Vectors.ik.k1), receive: CipherState(key: Vectors.ik.k2),
                                         handshakeHash: Data())
        let channel = HostChannel(hostId: "h", socket: socketChannel, keys: keys)
        await channel.startReceiving()
        let result = Task { try await channel.call("host.info") }

        guard case .binary(let data)? = await socket.sent() else { Issue.record("no frame"); return }
        #expect(data.prefix(4) == RelayMux.prefix(1))
        var hostRx = CipherState(key: Vectors.ik.k1)
        var assembler = RecordAssembler()
        let message = try #require(try assembler.accept(try hostRx.open(Data(data.dropFirst(5)))))
        let request = try JSONDecoder().decode(JSONValue.self, from: message)

        var hostTx = CipherState(key: Vectors.ik.k2)
        var encoder = RecordEncoder()
        let reply = try JSONEncoder().encode(JSONValue.object(["jsonrpc": "2.0", "id": request["id"]!, "result": ["ok": true]]))
        for record in try encoder.records(for: reply) {
            socket.frame(1, FrameKind.transport.rawValue, try hostTx.seal(record))
        }
        #expect(try await result.value == .object(["ok": true]))
    }
}

struct RelayMuxPoolTests {
    @Test func connectURLEncodesTheTicket() throws {
        // Go reads '+' in a query as a space.
        let url = try RelayMuxPool.connectURL(server: URL(string: "http://127.0.0.1:8080")!, ticket: "a+b/c")
        #expect(url.absoluteString == "ws://127.0.0.1:8080/api/v2/clients/connect?ticket=a%2Bb%2Fc")
        #expect(try RelayMuxPool.connectURL(server: URL(string: "https://outpost.example")!, ticket: "t").scheme == "wss")
    }

    @Test func dialsShareOneSocket() async {
        let made = CallCounter()
        let pool = RelayMuxPool(server: URL(string: "https://relay.test")!, ticket: { "t" },
                                makeSocket: { _ in made.increment(); return FakeMuxSocket() })
        let a = await pool.channel(for: "a") as? MuxChannel
        let b = await pool.channel(for: "b") as? MuxChannel
        #expect(a?.number == 1 && b?.number == 2)
        #expect(made.value == 1)
    }

    @Test func threeFailedSocketsGiveNoChannelWithAFreshTicketEach() async {
        let tickets = CallCounter()
        let urls = URLRecorder()
        let pool = RelayMuxPool(server: URL(string: "https://relay.test")!, ticket: { tickets.increment(); return "t\(tickets.value)" },
                                makeSocket: { url in
                                    urls.add(url)
                                    let socket = FakeMuxSocket(hello: false)
                                    socket.end()
                                    return socket
                                })
        #expect(await pool.channel(for: "a") == nil)
        #expect(urls.values.count == 3)
        #expect(tickets.value == 3)
        #expect(urls.values.allSatisfy { $0.path == "/api/v2/clients/connect" && $0.scheme == "wss" })
    }
}

final class CallCounter: @unchecked Sendable {
    private let lock = NSLock()
    private var count = 0
    var value: Int { lock.withLock { count } }
    func increment() { lock.withLock { count += 1 } }
}

final class URLRecorder: @unchecked Sendable {
    private let lock = NSLock()
    private var urls: [URL] = []
    var values: [URL] { lock.withLock { urls } }
    func add(_ url: URL) { lock.withLock { urls.append(url) } }
}
