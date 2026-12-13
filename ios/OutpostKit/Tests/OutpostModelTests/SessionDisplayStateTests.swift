import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport

struct SessionDisplayStateTests {
    func make(_ status: String, _ extra: [String: JSONValue] = [:]) -> Session {
        var json: [String: JSONValue] = [
            "id": "s", "harness": "claude", "cwd": "/w", "mode": "ask", "plan": .bool(false), "status": .string(status),
            "backgroundTasks": .array([]), "external": .bool(false), "createdAt": "x", "updatedAt": "x",
        ]
        json.merge(extra) { $1 }
        return try! JSONValue.object(json).decode(Session.self)
    }

    func prep(_ phase: String, done: Int? = nil, total: Int? = nil) -> JSONValue {
        var p: [String: JSONValue] = ["phase": .string(phase), "key": "k", "attempt": "1", "branch": "b", "from": "main",
                                      "startedAt": "x", "reportedAt": "x"]
        if let done { p["done"] = .number(Double(done)) }
        if let total { p["total"] = .number(Double(total)) }
        return .object(p)
    }

    @Test func statuses() {
        #expect(SessionDisplayState(make("idle")) == .init(label: "Idle", tone: .muted, live: false))
        #expect(SessionDisplayState(make("running")) == .init(label: "Working", tone: .accent, live: true))
        #expect(SessionDisplayState(make("starting")) == .init(label: "Starting", tone: .info, live: true))
        #expect(SessionDisplayState(make("failed")).label == "Failed")
        #expect(SessionDisplayState(make("failed", ["lastError": .object(["class": "usage_limit", "message": "m"])])).label == "Usage limit")
        #expect(SessionDisplayState(make("rebooting")) == .init(label: "rebooting", tone: .muted, live: false))
        #expect(SessionDisplayState(make("running", ["archivedAt": "x"])) == .init(label: "Complete", tone: .muted, live: false))
        #expect(!SessionDisplayState(make("running"), stale: true).live)
    }

    @Test func waitingSaysWhatKind() {
        func kind(_ k: String) -> Session { make("waiting", ["pendingRequest": .object(["id": "r", "kind": .string(k), "createdAt": "x"])]) }
        #expect(SessionDisplayState(kind("question")).label == "Question")
        #expect(SessionDisplayState(kind("elicitation")).label == "Question")
        #expect(SessionDisplayState(kind("plan")).label == "Plan to review")
        #expect(SessionDisplayState(kind("command")).label == "Approval")
        #expect(SessionDisplayState(make("waiting")).label == "Approval")
        #expect(SessionDisplayState(make("waiting")).tone == .warning)
    }

    @Test func preparation() {
        #expect(SessionDisplayState(make("starting", ["preparation": prep("checkout", done: 1, total: 2)])).label == "Checking out files 50%")
        #expect(SessionDisplayState(make("starting", ["preparation": prep("import", done: 1, total: 8)])).label == "Importing objects 12%")
        #expect(SessionDisplayState(make("starting", ["preparation": prep("fetch")])).label == "Fetching")
        #expect(SessionDisplayState(make("idle", ["preparation": prep("failed", done: 1, total: 2)])) == .init(label: "Setup failed", tone: .danger, live: false))
        #expect(SessionDisplayState(make("idle", ["preparation": prep("cancelled")])) == .init(label: "Draft", tone: .muted, live: false))
        #expect(SessionDisplayState(make("starting", ["preparation": prep("checkout")]), stale: true).tone == .muted)
        #expect(SessionDisplayState(make("starting", ["preparation": prep("checkout")]), stale: true).live == false)
    }
}
