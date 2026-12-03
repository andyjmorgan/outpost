import Foundation
import Testing
@testable import OutpostModel
import OutpostWire

struct AgentTranscriptTests {
    let messages = [
        ClaudeHistoryMessage(role: "user", content: "Find the callers", at: "2026-12-01T00:00:00Z", uuid: "u1", position: 0),
        ClaudeHistoryMessage(role: "assistant", content: [
            ["type": "thinking", "thinking": "Search first."],
            ["type": "tool_use", "id": "t1", "name": "Grep", "input": ["pattern": "seal"]],
        ], at: "2026-12-01T00:00:01Z", uuid: "u2", position: 1),
        ClaudeHistoryMessage(role: "user", content: [
            ["type": "tool_result", "tool_use_id": "t1", "content": [["type": "text", "text": "a.swift:3"]], "is_error": false],
        ], at: "2026-12-01T00:00:02Z", uuid: "u3", position: 2),
        ClaudeHistoryMessage(role: "assistant", content: [["type": "text", "text": "One caller."]],
                             at: "2026-12-01T00:00:03Z", uuid: "u4", position: 3),
    ]

    @Test func mapsBlocksAndCompletesTools() {
        let items = AgentTranscript.items(messages, sessionId: "s")
        #expect(items.map(\.type) == ["user_message", "reasoning", "tool", "assistant_message"])
        #expect(items[2].status == .completed)
        #expect(items[2].body["output"]?.stringValue == "a.swift:3")
        #expect(items[2].endedAt == "2026-12-01T00:00:02Z")
        #expect(items[3].body["text"]?.stringValue == "One caller.")
    }

    @Test func failedResultFailsTheTool() {
        let failed = [messages[1], ClaudeHistoryMessage(role: "user", content: [
            ["type": "tool_result", "tool_use_id": "t1", "content": "no such file", "is_error": true],
        ], uuid: "u3", position: 2)]
        let tool = AgentTranscript.items(failed, sessionId: "s").first { $0.type == "tool" }
        #expect(tool?.status == .failed)
        #expect(tool?.body["output"]?.stringValue == "no such file")
    }

    @Test func mergeKeepsOrderAndOlderPages() {
        let newest = ClaudeHistoryResult(sessionId: "s", messages: Array(messages[2...]), truncated: true)
        var loaded = AgentTranscript.merge([], hasOlder: false, page: newest)
        #expect(loaded.hasOlder)
        let older = ClaudeHistoryResult(sessionId: "s", messages: Array(messages[..<3]), truncated: false)
        loaded = AgentTranscript.merge(loaded.messages, hasOlder: loaded.hasOlder, page: older)
        #expect(loaded.messages.map(\.uuid) == ["u1", "u2", "u3", "u4"])
        #expect(!loaded.hasOlder)
        let poll = ClaudeHistoryResult(sessionId: "s", messages: Array(messages[3...]), truncated: true)
        loaded = AgentTranscript.merge(loaded.messages, hasOlder: loaded.hasOlder, page: poll)
        #expect(loaded.messages.count == 4)
        #expect(!loaded.hasOlder)
    }
}
