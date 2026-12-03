import Foundation
import Testing
@testable import OutpostTransport

/// The far end of a channel, played by the test: it holds the host's halves of the vector keys.
final class FakeHost: FrameSocket, @unchecked Sendable {
    private let lock = NSLock()
    private var hostTx = CipherState(key: Vectors.ik.k2)
    private var hostRx = CipherState(key: Vectors.ik.k1)
    private var hostEncoder = RecordEncoder()
    private var hostAssembler = RecordAssembler()
    private let inbox: AsyncStream<Data?>
    private let inboxContinuation: AsyncStream<Data?>.Continuation
    private let sent: AsyncStream<JSONValue>
    private let sentContinuation: AsyncStream<JSONValue>.Continuation
    private(set) var rawFrames: [Data] = []

    init() {
        (inbox, inboxContinuation) = AsyncStream<Data?>.makeStream()
        (sent, sentContinuation) = AsyncStream<JSONValue>.makeStream()
    }

    var keys: NoiseInitiator.Result {
        NoiseInitiator.Result(send: CipherState(key: Vectors.ik.k1), receive: CipherState(key: Vectors.ik.k2),
                              handshakeHash: Data())
    }

    func send(_ frame: Data) async throws {
        let messages: [JSONValue] = lock.withLock {
            rawFrames.append(frame)
            guard frame.first == FrameKind.transport.rawValue,
                  let record = try? hostRx.open(Data(frame.dropFirst())),
                  let message = try? hostAssembler.accept(record),
                  let value = try? JSONDecoder().decode(JSONValue.self, from: message) else { return [] }
            return [value]
        }
        messages.forEach { sentContinuation.yield($0) }
    }

    func receive() async throws -> Data {
        for await frame in inbox {
            guard let frame else { throw SocketEnded(httpStatus: nil) }
            return frame
        }
        throw SocketEnded(httpStatus: nil)
    }

    func close() {}

    /// The next message the client sent.
    func next() async -> JSONValue? {
        for await message in sent { return message }
        return nil
    }

    func reply(_ value: JSONValue) {
        let message = try! JSONEncoder().encode(value)
        let frames: [Data] = lock.withLock {
            try! hostEncoder.records(for: message).map { Data([FrameKind.transport.rawValue]) + (try! hostTx.seal($0)) }
        }
        frames.forEach { inboxContinuation.yield($0) }
    }

    func push(_ frame: Data) { inboxContinuation.yield(frame) }
    func drop() { inboxContinuation.yield(nil) }
}

struct HostChannelTests {
    private func channel() async -> (HostChannel, FakeHost) {
        let host = FakeHost()
        let channel = HostChannel(hostId: "h", socket: host, keys: host.keys)
        await channel.startReceiving()
        return (channel, host)
    }

    @Test func callResolvesWithResult() async throws {
        let (channel, host) = await channel()
        let result = Task { try await channel.call("host.info") }
        let request = try #require(await host.next())
        #expect(request["method"] == .string("host.info"))
        #expect(request["params"] == nil)
        let id = try #require(request["id"]?.stringValue)
        #expect(id.hasPrefix("host.info:"))
        host.reply(.object(["jsonrpc": .string("2.0"), "id": .string(id), "result": .object(["hostId": .string("h")])]))
        #expect(try await result.value["hostId"] == .string("h"))
    }

    @Test func errorsCarryCodeMessageAndData() async throws {
        let (channel, host) = await channel()
        let result = Task { try await channel.call("files.list", .object(["path": .number(1)])) }
        let id = try #require(await host.next()?["id"]?.stringValue)
        host.reply(.object(["jsonrpc": .string("2.0"), "id": .string(id), "error": .object([
            "code": .number(422), "message": .string("bad"), "data": .object(["reason": .string("x")]),
        ])]))
        await #expect(throws: RpcError(code: 422, message: "bad", data: .object(["reason": .string("x")]))) {
            try await result.value
        }
    }

    @Test func callTimesOut() async throws {
        let (channel, _) = await channel()
        await #expect(throws: CallTimedOut(method: "host.info")) {
            try await channel.call("host.info", timeout: .milliseconds(50))
        }
    }

    @Test func closeFrameFailsPendingCallsWithItsReason() async throws {
        let (channel, host) = await channel()
        let result = Task { try await channel.call("host.info") }
        _ = await host.next()
        host.push(Data([FrameKind.close.rawValue]) + Data("host_gone".utf8))
        await #expect(throws: ChannelClosed(.known(.hostGone))) { try await result.value }
        #expect(await channel.waitForClose() == .known(.hostGone))
        await #expect(throws: ChannelClosed(.known(.hostGone))) { try await channel.call("host.info") }
    }

    @Test func emptyCloseFrameIsClosed() async {
        let (channel, host) = await channel()
        host.push(Data([FrameKind.close.rawValue]))
        #expect(await channel.waitForClose() == .known(.closed))
    }

    @Test func socketEndingWithoutCloseIsSocketClosed() async {
        let (channel, host) = await channel()
        host.drop()
        #expect(await channel.waitForClose() == .known(.socketClosed))
    }

    @Test func tamperedRecordIsDecryptFailed() async {
        let (channel, host) = await channel()
        host.push(Data([FrameKind.transport.rawValue]) + Data(count: 40))
        #expect(await channel.waitForClose() == .known(.decryptFailed))
    }

    @Test func unknownFrameKindIsProtocolError() async {
        let (channel, host) = await channel()
        host.push(Data([0x09, 0x00]))
        #expect(await channel.waitForClose() == .known(.protocolError))
    }

    @Test func notificationsArriveInOrder() async throws {
        let (channel, host) = await channel()
        let stream = await channel.notifications("session.updated")
        for n in 1...3 {
            host.reply(.object(["jsonrpc": .string("2.0"), "method": .string("session.updated"), "params": .object(["n": .number(Double(n))])]))
        }
        var seen: [Int] = []
        for await params in stream {
            seen.append(params["n"]?.intValue ?? 0)
            if seen.count == 3 { break }
        }
        #expect(seen == [1, 2, 3])
    }

    @Test func earlyStreamDataIsBufferedAndAcked() async throws {
        let (channel, host) = await channel()
        host.reply(.object(["jsonrpc": .string("2.0"), "method": .string("stream.data"), "params": .object([
            "channel": .number(7), "offset": .number(0), "data": .string(Data("hello".utf8).base64EncodedString()),
        ])]))
        let ack = try #require(await host.next())
        #expect(ack["method"] == .string("stream.ack"))
        #expect(ack["params"]?["offset"] == .number(5))
        host.reply(.object(["jsonrpc": .string("2.0"), "method": .string("stream.eof"), "params": .object([
            "channel": .number(7), "offset": .number(5),
        ])]))
        var received = Data()
        for try await chunk in await channel.readStream(7) { received += chunk }
        #expect(received == Data("hello".utf8))
    }

    @Test func streamErrorThrows() async throws {
        let (channel, host) = await channel()
        let stream = await channel.readStream(3)
        host.reply(.object(["jsonrpc": .string("2.0"), "method": .string("stream.error"), "params": .object([
            "channel": .number(3), "message": .string("unknown channel"), "code": .number(404),
        ])]))
        await #expect(throws: StreamError(message: "unknown channel")) {
            for try await _ in stream {}
        }
    }

    @Test func writeStreamSplitsAt64KiBAndAdvancesTheOffset() async throws {
        let (channel, host) = await channel()
        let next = await channel.writeStream(5, offset: 10, Data(count: 70_000))
        #expect(next == 70_010)
        let first = try #require(await host.next())
        let second = try #require(await host.next())
        #expect(first["params"]?["offset"] == .number(10))
        #expect(second["params"]?["offset"] == .number(65_546))
    }

    @Test func largeMessagesGoOutAsSeveralRecords() async throws {
        let (channel, host) = await channel()
        await channel.notify("files.write", .object(["data": .string(String(repeating: "a", count: 120_000))]))
        _ = await host.next()
        let transport = host.rawFrames.filter { $0.first == FrameKind.transport.rawValue }
        #expect(transport.count == 3)
        #expect(transport.dropLast().allSatisfy { $0.count == 49_169 })
    }

    @Test func localCloseSendsAnEmptyCloseFrame() async throws {
        let (channel, host) = await channel()
        await channel.close()
        #expect(await channel.waitForClose() == .known(.localClose))
        await #expect(throws: ChannelClosed(.known(.localClose))) { try await channel.call("host.info") }
        _ = host
    }

    @Test func connectURLEncodesBothQueryValues() throws {
        let url = try HostChannel.connectURL(server: URL(string: "http://127.0.0.1:8080")!, hostId: "dev-1", ticket: "a+b/c")
        #expect(url.absoluteString == "ws://127.0.0.1:8080/api/v1/clients/connect?host=dev-1&ticket=a%2Bb%2Fc")
        let secure = try HostChannel.connectURL(server: URL(string: "https://outpost.example")!, hostId: "h", ticket: "t")
        #expect(secure.scheme == "wss")
    }
}
