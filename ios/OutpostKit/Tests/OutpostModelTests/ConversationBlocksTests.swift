import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport

struct ConversationBlocksTests {
    func item(_ id: String, _ type: String, turn: String = "t1", status: String = "completed", parent: String? = nil,
              text: String? = nil, request: String? = nil, start: String = "2026-12-01T00:00:00Z", end: String? = nil) -> SessionItem {
        var body: [String: JSONValue] = [:]
        if let text { body["text"] = .string(text) }
        if let request { body["requestId"] = .string(request) }
        return SessionItem(id: id, sessionId: "s", turnId: turn, parentItemId: parent, ordinal: 0, type: type, status: ItemStatus(rawValue: status),
                           startedAt: start, endedAt: end, body: .object(body))
    }

    func request(_ id: String, _ status: String) -> SessionRequest {
        try! JSONValue.object(["id": .string(id), "sessionId": "s", "turnId": "t1", "itemId": "i", "kind": "command",
                               "status": .string(status), "title": "Run", "detail": [:], "options": [], "questions": [],
                               "answer": "live", "createdAt": "x"]).decode(SessionRequest.self)
    }

    @Test func workInOneTurnFoldsIntoOneRun() {
        let c = Conversation(items: [
            item("u", "user_message", text: "hi"), item("r", "reasoning"), item("c", "command"),
            item("blank", "assistant_message", text: "  "), item("t", "tool"), item("a", "assistant_message", text: "done"),
        ], requests: [:])
        #expect(c.blocks.map(\.id) == ["u", "work-r", "a"])
        #expect(c.blocks[1].items.map(\.id) == ["r", "c", "t"])
    }

    @Test func mcpSignInLinksStayOutOfTheConversation() {
        var mcp = item("l", "link", text: "Sign in")
        mcp.body = .object(["source": "mcp", "url": "https://example.com"])
        let c = Conversation(items: [item("c1", "command"), mcp, item("c2", "command"), item("other", "link")], requests: [:])
        #expect(c.blocks.map(\.id) == ["work-c1", "other"])
    }

    @Test func aNoteToTheOperatorStandsOutsideTheRun() {
        var note = item("n", "tool")
        note.body = .object([
            "name": "mcp__outpost-local__notify_operator", "server": "outpost-local",
            "input": .object(["kind": "info", "message": "Backup finished"]),
            "output": "Notification queued.",
        ])
        let c = Conversation(items: [item("c1", "command"), note, item("c2", "command")], requests: [:])
        #expect(c.blocks.map(\.id) == ["work-c1", "n", "work-c2"])
    }

    @Test func aRunNeverSpansTurns() {
        let c = Conversation(items: [item("c1", "command", turn: "t1"), item("c2", "command", turn: "t2")], requests: [:])
        #expect(c.blocks.map(\.id) == ["work-c1", "work-c2"])
        #expect(c.closesTurn(at: 0))
    }

    @Test func pendingRequestsStandAloneAndAnsweredOnesJoinTheRun() {
        let requests = ["p": request("p", "pending"), "r": request("r", "resolved")]
        let c = Conversation(items: [
            item("c1", "command"), item("q1", "request", request: "r"), item("c2", "command"),
            item("q2", "request", request: "p"), item("q3", "request", request: "unknown"),
        ], requests: requests)
        #expect(c.blocks.map(\.id) == ["work-c1", "q2", "q3"])
        #expect(c.blocks[0].items.map(\.id) == ["c1", "q1", "c2"])
    }

    @Test func subAgentStepsGoUnderTheirParentWhenItIsLoaded() {
        let c = Conversation(items: [
            item("sub", "subagent"), item("s1", "command", parent: "sub"), item("s2", "command", parent: "elsewhere"),
        ], requests: [:])
        #expect(c.children["sub"]?.map(\.id) == ["s1"])
        #expect(c.blocks.map(\.id) == ["sub", "work-s2"])
    }

    @Test func runSummary() {
        let items = [item("a", "command", start: "2026-12-01T00:00:00Z"), item("b", "command", status: "failed", start: "2026-12-01T00:01:00Z", end: "2026-12-01T00:01:08Z")]
        let done = RunSummary(items, working: false)
        #expect(done.title == "Worked for 1m 8s")
        #expect(done.steps == "2 steps")
        #expect(done.failed == 1)
        let live = RunSummary([items[0]], working: true, now: Timestamp.parse("2026-12-01T00:00:00.4Z")!)
        #expect(live.title == "Working")
        #expect(live.steps == "1 step")
    }

    @Test(arguments: [(48_000.0, "48s"), (68_000, "1m 8s"), (120_000, "2m 0s"), (3_599_000, "59m 59s"),
                      (3_600_000, "1h 0m"), (116_940_000, "32h 29m"), (-5, "0s")])
    func clock(_ ms: Double, _ expected: String) {
        #expect(RunSummary.clock(ms) == expected)
    }
}
