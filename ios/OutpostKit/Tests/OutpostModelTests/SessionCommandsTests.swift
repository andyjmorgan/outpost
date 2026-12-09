import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport

/// A connection that records commands and can drop the first few.
final class CommandRecorder: HostConnection, @unchecked Sendable {
    let hostId = "h"
    private let lock = NSLock()
    private(set) var commands: [JSONValue] = []
    var dropFirst = 0
    var refuse: RpcError?

    func call(_ method: String, _ params: JSONValue?, timeout: Duration) async throws -> JSONValue {
        try lock.withLock {
            commands.append(params ?? .null)
            if dropFirst > 0 {
                dropFirst -= 1
                throw ChannelClosed(.known(.hostGone))
            }
            if let refuse { throw refuse }
            return .object(["seq": .number(Double(commands.count))])
        }
    }

    func notifications(_ method: String) async -> AsyncStream<JSONValue> { AsyncStream { $0.finish() } }
    func notify(_ method: String, _ params: JSONValue?) async {}
    func close() async {}
    func waitForClose() async -> CloseReason { .known(.localClose) }
    var closeReason: CloseReason? { nil }
}

struct SessionCommandsTests {
    func request(kind: String, questions: Bool) -> SessionRequest {
        var json: [String: JSONValue] = [
            "id": "req_1", "sessionId": "s", "turnId": "t", "itemId": "i", "kind": .string(kind), "status": "pending",
            "title": "T", "detail": [:], "options": [["decision": "accept", "label": "Answer"], ["decision": "decline", "label": "Skip"]],
            "questions": [], "answer": "live", "createdAt": "x",
        ]
        if questions {
            json["questions"] = [["id": "q0", "text": "Which database?", "options": [["label": "Postgres"]], "multi": false, "freeText": true]]
        }
        return try! JSONValue.object(json).decode(SessionRequest.self)
    }

    @Test func aDroppedChannelResendsTheSameCommandId() async throws {
        let conn = CommandRecorder()
        conn.dropFirst = 2
        let commands = SessionCommands(sessionId: "s") { conn }
        let seq = try await commands.send("hello", messageId: "msg_1")
        #expect(seq == 3)
        let ids = conn.commands.map { $0["id"] }
        #expect(ids.count == 3)
        #expect(Set(ids.compactMap { $0?.stringValue }).count == 1)
        #expect(conn.commands.last?["op"] == "turn.send")
        #expect(conn.commands.last?["sessionId"] == "s")
        #expect(conn.commands.last?["args"]?["messageId"] == "msg_1")
        #expect(conn.commands.last?["args"]?["delivery"] == "steer")
    }

    @Test func forkNamesTheNewSessionAndTheReply() async throws {
        let conn = CommandRecorder()
        _ = try await SessionCommands(sessionId: "s") { conn }.fork(newSessionId: "ses_new", fromItemId: "item_9", title: "Port (fork)")
        #expect(conn.commands.last?["op"] == "session.fork")
        #expect(conn.commands.last?["args"] == ["sessionId": "ses_new", "fromItemId": "item_9", "title": "Port (fork)"])
    }

    @Test func aForkFromActivityTakesTheConversationAsItStands() async throws {
        let conn = CommandRecorder()
        _ = try await SessionCommands(sessionId: "s") { conn }.fork(newSessionId: "ses_new", fromItemId: nil, title: "Port (fork)")
        #expect(conn.commands.last?["args"] == ["sessionId": "ses_new", "title": "Port (fork)"])
    }

    @Test func aReminderIsSetAtATimeAndClearedWithNone() async throws {
        let conn = CommandRecorder()
        let commands = SessionCommands(sessionId: "s") { conn }
        _ = try await commands.remind(at: Date(timeIntervalSince1970: 1_796_000_000))
        #expect(conn.commands.last?["op"] == "session.remind")
        #expect(conn.commands.last?["args"] == ["at": "2026-11-30T00:53:20.000Z"])
        _ = try await commands.remind(at: nil)
        #expect(conn.commands.last?["args"] == [:])
    }

    @Test(arguments: [("Port", "Port (fork)"), ("Port (fork)", "Port (fork 2)"), ("Port (fork 2)", "Port (fork 3)"), ("A (forked)", "A (forked) (fork)")])
    func forkNames(_ title: String, _ expected: String) {
        #expect(ForkPoints.name(for: title) == expected)
    }

    @Test func deleteSendsEmptyArgs() async throws {
        let conn = CommandRecorder()
        _ = try await SessionCommands(sessionId: "s") { conn }.delete()
        #expect(conn.commands.last?["op"] == "session.delete")
        #expect(conn.commands.last?["args"] == [:])
    }

    @Test func aRefusalIsNotRetried() async {
        let conn = CommandRecorder()
        conn.refuse = RpcError(code: 409, message: "nothing is running in this session", data: nil)
        let commands = SessionCommands(sessionId: "s") { conn }
        await #expect(throws: RpcError(code: 409, message: "nothing is running in this session", data: nil)) {
            try await commands.interrupt()
        }
        #expect(conn.commands.count == 1)
    }

    @Test func answersGoWithAcceptOnlyWhenThereAreQuestions() async throws {
        let conn = CommandRecorder()
        let commands = SessionCommands(sessionId: "s") { conn }
        _ = try await commands.answer(request(kind: "question", questions: true), decision: "accept", answers: ["q0": ["Postgres"]])
        _ = try await commands.answer(request(kind: "question", questions: true), decision: "decline", answers: ["q0": ["Postgres"]])
        _ = try await commands.answer(request(kind: "command", questions: false), decision: "accept", answers: [:])
        #expect(conn.commands[0]["args"] == ["requestId": "req_1", "decision": "accept", "answers": ["q0": ["Postgres"]]])
        #expect(conn.commands[1]["args"] == ["requestId": "req_1", "decision": "decline"])
        #expect(conn.commands[2]["args"] == ["requestId": "req_1", "decision": "accept"])
    }

    @Test func chattingAboutAQuestionDeclinesWithTheNote() async throws {
        let conn = CommandRecorder()
        let commands = SessionCommands(sessionId: "s") { conn }
        _ = try await commands.answer(request(kind: "question", questions: true), decision: "decline", feedback: "Which is cheaper?")
        #expect(conn.commands[0]["args"] == ["requestId": "req_1", "decision": "decline", "feedback": "Which is cheaper?"])
    }

    @Test func aCodexFormSendsItsAnswers() async throws {
        let conn = CommandRecorder()
        let commands = SessionCommands(sessionId: "s") { conn }
        _ = try await commands.answer(request(kind: "elicitation", questions: true), decision: "accept", answers: ["q0": ["x"]])
        #expect(conn.commands[0]["args"]?["answers"] == ["q0": ["x"]])
    }

    @Test func questionValues() throws {
        let single = try JSONValue.object(["id": "q", "text": "t", "options": [], "multi": false, "freeText": true]).decode(SessionQuestion.self)
        let multi = try JSONValue.object(["id": "q", "text": "t", "options": [], "multi": true, "freeText": true]).decode(SessionQuestion.self)
        #expect(QuestionAnswer.values(single, picked: ["A"], typed: "  ") == ["A"])
        #expect(QuestionAnswer.values(single, picked: ["A"], typed: " own ") == ["own"])
        #expect(QuestionAnswer.values(multi, picked: ["A", "B"], typed: "own") == ["A", "B", "own"])
        #expect(QuestionAnswer.complete([single], ["q": []]) == false)
        #expect(QuestionAnswer.complete([single], ["q": ["A"]]))
    }
}
