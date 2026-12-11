import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport

struct OperatorNoteTests {
    func tool(_ name: String, input: [String: JSONValue] = [:], output: String = "Notification queued.", error: Bool = false, status: String = "completed") -> SessionItem {
        SessionItem(id: "n", sessionId: "s", turnId: "t", ordinal: 0, type: "tool", status: ItemStatus(rawValue: status),
                    startedAt: "2026-12-11T12:00:00Z",
                    body: .object([
                        "name": .string(name), "server": "outpost-local",
                        "input": .object(input), "output": .string(output), "isError": .bool(error),
                    ]))
    }

    @Test func readsAnInfoNoteAndASteerNote() {
        let info = OperatorNote.read(tool("mcp__outpost-local__notify_operator", input: ["kind": "info", "message": "Agent v0.1.527 is live"]))
        #expect(info?.kind == "info")
        #expect(info?.label == "Notified you")
        #expect(info?.message == "Agent v0.1.527 is live")
        #expect(info?.reason == "")

        let steer = OperatorNote.read(tool("notify_operator", input: ["message": "Come and look"]))
        #expect(steer?.kind == "steer")
        #expect(steer?.label == "Needs you")
    }

    @Test func saysWhenItIsStillSendingOrDidNotSend() {
        #expect(OperatorNote.read(tool("notify_operator", input: ["kind": "info", "message": "Backup finished"], status: "running"))?.label == "Notifying you")
        let failed = OperatorNote.read(tool("notify_operator", input: ["kind": "info", "message": "Backup finished"], output: "nobody to notify: no phone", error: true, status: "failed"))
        #expect(failed?.label == "Not sent")
        #expect(failed?.reason == "nobody to notify: no phone")
        #expect(failed?.message == "Backup finished")
    }

    @Test func leavesEveryOtherToolAlone() {
        #expect(OperatorNote.read(tool("Read", input: ["file_path": "a.go"])) == nil)
        #expect(OperatorNote.read(tool("mcp__github__list_issues", input: ["repo": "outpost"])) == nil)
        #expect(OperatorNote.read(tool("mcp__outpost-local__sessions_list")) == nil)
    }
}
