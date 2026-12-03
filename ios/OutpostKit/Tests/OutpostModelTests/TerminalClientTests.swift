import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport

/// A machine with one pty: records calls and writes, and lets a test push output, exits and drops.
final class FakeTerminalMachine: TerminalLink, @unchecked Sendable {
    private let lock = NSLock()
    private(set) var calls: [(method: String, params: JSONValue?)] = []
    private(set) var writes: [(offset: Int, data: Data)] = []
    var answer: (String, JSONValue?) throws -> JSONValue = { _, _ in .object([:]) }
    private var reason: CloseReason?
    private var closeWaiters: [CheckedContinuation<CloseReason, Never>] = []
    private var sinks: [Int: AsyncThrowingStream<Data, Error>.Continuation] = [:]
    private var early: [Int: [Result<Data, StreamError>]] = [:]
    private var exits: [AsyncStream<JSONValue>.Continuation] = []

    func call(_ method: String, _ params: JSONValue?, timeout: Duration) async throws -> JSONValue {
        let answer = lock.withLock { () -> (String, JSONValue?) throws -> JSONValue in
            calls.append((method, params))
            return self.answer
        }
        if let reason = lock.withLock({ reason }) { throw ChannelClosed(reason) }
        return try answer(method, params)
    }

    func notifications(_ method: String) async -> AsyncStream<JSONValue> {
        let (stream, continuation) = AsyncStream<JSONValue>.makeStream()
        if method == "process.exited" { lock.withLock { exits.append(continuation) } }
        return stream
    }

    func readStream(_ channel: Int) async -> AsyncThrowingStream<Data, Error> {
        let (stream, continuation) = AsyncThrowingStream<Data, Error>.makeStream()
        let waiting = lock.withLock { () -> [Result<Data, StreamError>] in
            sinks[channel] = continuation
            return early.removeValue(forKey: channel) ?? []
        }
        for item in waiting {
            switch item {
            case .success(let bytes): continuation.yield(bytes)
            case .failure(let error): continuation.finish(throwing: error)
            }
        }
        return stream
    }

    func writeStream(_ channel: Int, offset: Int, _ bytes: Data) async -> Int {
        lock.withLock { writes.append((offset, bytes)) }
        return offset + bytes.count
    }

    func waitForClose() async -> CloseReason {
        if let reason = lock.withLock({ reason }) { return reason }
        return await withCheckedContinuation { c in lock.withLock { closeWaiters.append(c) } }
    }

    var closeReason: CloseReason? { lock.withLock { reason } }

    /// Like the real channel, bytes for a stream nobody reads yet wait for its reader.
    func push(_ channel: Int, _ text: String) {
        let bytes = Data(text.utf8)
        let sink = lock.withLock { () -> AsyncThrowingStream<Data, Error>.Continuation? in
            if let sink = sinks[channel] { return sink }
            early[channel, default: []].append(.success(bytes))
            return nil
        }
        sink?.yield(bytes)
    }

    func streamError(_ channel: Int, _ message: String) {
        let error = StreamError(message: message)
        let sink = lock.withLock { () -> AsyncThrowingStream<Data, Error>.Continuation? in
            if let sink = sinks.removeValue(forKey: channel) { return sink }
            early[channel, default: []].append(.failure(error))
            return nil
        }
        sink?.finish(throwing: error)
    }

    func exit(_ id: String, code: Int) {
        let params: JSONValue = .object(["id": .string(id), "pid": .number(1), "exitCode": .number(Double(code)),
                                         "offsets": .object([:])])
        lock.withLock { exits }.forEach { $0.yield(params) }
    }

    func drop() {
        let waiters = lock.withLock { () -> [CheckedContinuation<CloseReason, Never>] in
            reason = .known(.socketClosed)
            defer { closeWaiters = [] }
            return closeWaiters
        }
        waiters.forEach { $0.resume(returning: .known(.socketClosed)) }
    }

    func methods() -> [String] { lock.withLock { calls.map(\.method) } }
}

private func opened(channel: Int) -> JSONValue {
    .object(["id": .string("t"), "pid": .number(1), "channel": .number(Double(channel))])
}

private func reattached(channel: Int, stdin: Int, running: Bool = true) -> JSONValue {
    .object(["id": .string("t"), "pid": .number(1), "running": .bool(running),
             "channels": .object(["tty": .number(Double(channel))]),
             "offsets": .object(["stdin": .number(Double(stdin)), "tty": .number(0)])])
}

@MainActor
private func settle(_ until: @escaping @MainActor () -> Bool) async {
    for _ in 0..<500 where !until() { try? await Task.sleep(for: .milliseconds(2)) }
}

@MainActor
struct TerminalClientTests {
    @Test func opensWithTheRealGridThenStreamsBothWays() async throws {
        let machine = FakeTerminalMachine()
        machine.answer = { method, _ in method == "terminal.open" ? opened(channel: 3) : .object(["ok": .bool(true)]) }
        let client = TerminalClient(id: "term-1", hostId: "h", cwd: "/work", connect: { _ in machine }, sleep: { _ in })
        var out = Data()
        client.output = { out.append($0) }
        #expect(client.state == .opening)
        client.start(cols: 50, rows: 30)
        await settle { client.state == .live }
        let open = try #require(machine.calls.first { $0.method == "terminal.open" }?.params)
        #expect(open["cols"]?.intValue == 50 && open["rows"]?.intValue == 30)
        #expect(open["id"]?.stringValue == "term-1" && open["cwd"]?.stringValue == "/work")
        #expect(open["allowOutsideHome"] == .bool(true))

        machine.push(3, "$ ")
        await settle { out.count == 2 }
        #expect(String(decoding: out, as: UTF8.self) == "$ ")

        client.send(Data("e".utf8))
        client.send(Data("cho".utf8))
        await settle { machine.writes.count == 2 }
        #expect(machine.writes.map(\.offset) == [0, 1])
    }

    @Test func rejoinsFromTheBytesSeenAfterADrop() async throws {
        let first = FakeTerminalMachine(), second = FakeTerminalMachine()
        first.answer = { method, _ in method == "terminal.open" ? opened(channel: 3) : .object([:]) }
        second.answer = { method, _ in method == "process.reattach" ? reattached(channel: 9, stdin: 21) : .object([:]) }
        let links = Links([first, second])
        let client = TerminalClient(id: "term-2", hostId: "h", connect: { _ in try await links.next() }, sleep: { _ in })
        client.start(cols: 80, rows: 24)
        await settle { client.state == .live }
        first.push(3, "hello")
        try await Task.sleep(for: .milliseconds(20))
        first.drop()
        await settle { client.state == .live && second.methods().contains("process.reattach") }
        let params = try #require(second.calls.first { $0.method == "process.reattach" }?.params)
        #expect(params["offsets"]?["tty"]?.intValue == 5)
        client.send(Data("x".utf8))
        await settle { !second.writes.isEmpty }
        #expect(second.writes.first?.offset == 21)
    }

    @Test func givesUpAfterFiveTriesAndRetryResets() async {
        let machine = FakeTerminalMachine()
        machine.answer = { _, _ in throw RpcError(code: 503, message: "busy") }
        let client = TerminalClient(hostId: "h", connect: { _ in machine }, sleep: { _ in })
        client.start(cols: 80, rows: 24)
        await settle { client.state == .notConnected }
        #expect(machine.methods().filter { $0 == "terminal.open" }.count == 5)
        #expect(client.state.note == "Not connected" && client.state.offersRetry)
        machine.answer = { method, _ in method == "terminal.open" ? opened(channel: 4) : .object([:]) }
        client.retry()
        await settle { client.state == .live }
        #expect(client.state == .live)
    }

    @Test func noSuchProcessEndsTheShellForGood() async {
        let first = FakeTerminalMachine(), second = FakeTerminalMachine()
        first.answer = { method, _ in method == "terminal.open" ? opened(channel: 3) : .object([:]) }
        second.answer = { _, _ in throw RpcError(code: 404, message: "no such process: term-x") }
        let links = Links([first, second])
        let client = TerminalClient(hostId: "h", connect: { _ in try await links.next() }, sleep: { _ in })
        var out = Data()
        client.output = { out.append($0) }
        client.start(cols: 80, rows: 24)
        await settle { client.state == .live }
        first.drop()
        await settle { client.state == .gone }
        #expect(out == TerminalClient.endedLine)
        #expect(client.state.ended)
    }

    @Test func anotherAttachmentTakesOverWithoutFightingBack() async {
        let machine = FakeTerminalMachine()
        machine.answer = { method, _ in method == "terminal.open" ? opened(channel: 3) : .object([:]) }
        let client = TerminalClient(hostId: "h", connect: { _ in machine }, sleep: { _ in })
        client.start(cols: 80, rows: 24)
        await settle { client.state == .live }
        machine.streamError(3, "reattached")
        await settle { client.state == .takenOver }
        try? await Task.sleep(for: .milliseconds(30))
        #expect(client.state == .takenOver)
        #expect(client.state.note == "Open in another window")
        #expect(!machine.methods().contains("process.reattach"))
    }

    @Test func exitReportsTheCode() async {
        let machine = FakeTerminalMachine()
        machine.answer = { method, _ in method == "terminal.open" ? opened(channel: 3) : .object([:]) }
        let client = TerminalClient(id: "term-3", hostId: "h", connect: { _ in machine }, sleep: { _ in })
        client.start(cols: 80, rows: 24)
        await settle { client.state == .live }
        machine.exit("term-other", code: 1)
        machine.exit("term-3", code: 0)
        await settle { client.state.ended }
        #expect(client.state == .exited(code: 0))
    }

    @Test func alreadyInUseRejoinsInstead() async {
        let machine = FakeTerminalMachine()
        machine.answer = { method, _ in
            switch method {
            case "terminal.open": throw RpcError(code: 409, message: "process id term-4 is already in use")
            case "process.reattach": return reattached(channel: 7, stdin: 0)
            default: return .object([:])
            }
        }
        let client = TerminalClient(id: "term-4", hostId: "h", connect: { _ in machine }, sleep: { _ in })
        client.start(cols: 80, rows: 24)
        await settle { client.state == .live }
        #expect(machine.methods().contains("process.reattach"))
    }

    @Test func closeSendsHangUp() async {
        let machine = FakeTerminalMachine()
        machine.answer = { method, _ in method == "terminal.open" ? opened(channel: 3) : .object([:]) }
        let client = TerminalClient(id: "term-5", hostId: "h", connect: { _ in machine }, sleep: { _ in })
        client.start(cols: 80, rows: 24)
        await settle { client.state == .live }
        client.close()
        await settle { machine.methods().contains("process.kill") }
        let kill = machine.calls.first { $0.method == "process.kill" }?.params
        #expect(kill?["signal"]?.stringValue == "HUP" && kill?["id"]?.stringValue == "term-5")
        #expect(client.state == .closed)
    }
}

/// Hands out one connection per dial, repeating the last.
private actor Links {
    private var queue: [FakeTerminalMachine]
    init(_ links: [FakeTerminalMachine]) { queue = links }
    func next() throws -> TerminalLink {
        queue.count > 1 ? queue.removeFirst() : queue[0]
    }
}
