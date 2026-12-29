import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport

struct BackgroundWorkTests {
    func task(_ id: String, kind: String = "command", started: String? = nil, extra: [String: JSONValue] = [:]) -> JSONValue {
        var t: [String: JSONValue] = ["id": .string(id), "kind": .string(kind), "title": .string("title \(id)")]
        if let started { t["startedAt"] = .string(started) }
        t.merge(extra) { $1 }
        return .object(t)
    }

    func row(_ host: String, _ machine: String, _ session: String, tasks: [JSONValue] = [], recent: [JSONValue]? = nil,
             stale: Bool = false, extra: [String: JSONValue] = [:]) -> ActivityRow {
        var json: [String: JSONValue] = [
            "id": .string(session), "harness": "claude", "cwd": "/w", "mode": "ask", "plan": .bool(false), "status": "running",
            "backgroundTasks": .array(tasks), "external": .bool(false), "createdAt": "x", "updatedAt": "x",
        ]
        if let recent { json["recentTasks"] = .array(recent) }
        json.merge(extra) { $1 }
        let s = try! JSONValue.object(json).decode(Session.self)
        return ActivityRow(hostId: host, machine: machine, stale: stale, session: s, title: "Session \(session)", folder: "w")
    }

    @Test func groupsByMachineLongestFirst() {
        let work = BackgroundWork(rows: [
            row("h2", "studio-mac", "a", tasks: [task("1", started: "2026-12-28T10:05:00Z"), task("2", started: "2026-12-28T10:00:00Z")]),
            row("h1", "minigpu", "b", tasks: [task("3"), task("4", kind: "subagent", started: "2026-12-28T09:00:00Z")]),
            row("h3", "build-box", "c"),
        ])
        #expect(work.machines.map(\.machine) == ["minigpu", "studio-mac"])
        #expect(work.machines[0].items.map(\.task.id) == ["4", "3"])   // no start goes last
        #expect(work.machines[1].items.map(\.task.id) == ["2", "1"])
        #expect(work.running == 4)
        #expect(work.summary.count == "4 in the background")
        #expect(work.summary.machines == "2 machines")
        #expect(work.machines[0].items[0].subagent)
    }

    @Test func leavesOutCompletedAndStaleSessions() {
        let work = BackgroundWork(rows: [
            row("h1", "minigpu", "a", tasks: [task("1")], extra: ["archivedAt": "2026-12-28T10:00:00Z"]),
            row("h2", "studio-mac", "b", tasks: [task("2")], stale: true),
        ])
        #expect(work.isEmpty)
        #expect(work.machines.isEmpty)
    }

    @Test func oneMachine() {
        let work = BackgroundWork(rows: [row("h1", "minigpu", "a", tasks: [task("1")])])
        #expect(work.summary.machines == "1 machine")
    }

    @Test func recentNewestFirstAndCapped() {
        let ended = (0..<15).map { i in
            task("r\(i)", started: "2026-12-28T09:00:00Z",
                 extra: ["status": "completed", "endedAt": .string(String(format: "2026-12-28T10:%02d:00Z", i))])
        }
        let unknown = task("u", started: "2026-12-28T11:00:00Z", extra: ["status": "unknown"])
        let work = BackgroundWork(rows: [row("h1", "minigpu", "a", recent: ended + [unknown])])
        #expect(work.recent.count == BackgroundWork.recentLimit)
        #expect(work.recent.first?.task.id == "u")   // ordered by its start, which is the latest
        #expect(work.recent[1].task.id == "r14")
        #expect(work.recent.allSatisfy { !$0.running })
        #expect(work.isEmpty)
    }

    @Test func words() {
        func item(_ status: String?, running: Bool) -> BackgroundWorkItem {
            let t = task("1", extra: status.map { ["status": .string($0)] } ?? [:])
            return BackgroundWork(rows: [row("h", "m", "s", tasks: running ? [t] : [], recent: running ? nil : [t])])
                .item("h/s/1")!
        }
        #expect(item("running", running: true).word == "Running")
        #expect(item(nil, running: true).word == "Running")
        #expect(item("completed", running: false).word == "Done")
        #expect(item("failed", running: false).word == "Failed")
        #expect(item("stopped", running: false).word == "Stopped")
        #expect(item("unknown", running: false).word == "Outcome unknown")
        #expect(item(nil, running: false).word == "Outcome unknown")
        #expect(item("vanished", running: false).word == "Outcome unknown")
    }

    @Test func detailSaysWhatItIsDoing() {
        let work = BackgroundWork(rows: [row("h", "m", "s", tasks: [
            task("c", extra: ["output": "  ok  internal/server  4.1s \n"]),
            task("a", kind: "subagent", extra: ["lastTool": "Read", "tools": .number(14), "agentType": "code-reviewer"]),
            task("one", kind: "subagent", extra: ["tools": .number(1)]),
            task("quiet"),
        ], recent: [
            task("f", extra: ["status": "failed", "exitCode": .number(1)]),
            task("ok", extra: ["status": "completed", "exitCode": .number(0)]),
        ])])
        #expect(work.item("h/s/c")?.detail == "ok  internal/server  4.1s")
        #expect(work.item("h/s/a")?.detail == "Read · 14 tools")
        #expect(work.item("h/s/a")?.subtitle == "Session s · code-reviewer")
        #expect(work.item("h/s/c")?.subtitle == "Session s")
        #expect(work.item("h/s/one")?.detail == "1 tool")
        #expect(work.item("h/s/quiet")?.detail == nil)
        #expect(work.item("h/s/f")?.detail == "exit 1")
        #expect(work.item("h/s/ok")?.detail == nil)
    }

    @Test func elapsed() {
        let now = Timestamp.parse("2026-12-28T10:10:00Z")!
        let work = BackgroundWork(rows: [row("h", "m", "s", tasks: [
            task("run", started: "2026-12-28T10:00:00Z"),
            task("nostart"),
        ], recent: [
            task("done", started: "2026-12-28T09:00:00Z", extra: ["status": "completed", "endedAt": "2026-12-28T09:00:12Z"]),
            task("unknown", started: "2026-12-28T09:00:00Z", extra: ["status": "unknown"]),
        ])])
        #expect(work.item("h/s/run")?.elapsed(now: now) == 600)
        #expect(work.item("h/s/nostart")?.elapsed(now: now) == nil)
        #expect(work.item("h/s/done")?.elapsed(now: now) == 12)
        #expect(work.item("h/s/unknown")?.elapsed(now: now) == nil)   // no end, so no duration
    }

    @Test func namedAgentSessionsOpenAsChats() {
        let work = BackgroundWork(rows: [row("h", "m", "s", tasks: [task("1")],
                                             extra: ["agent": .object(["job": "j", "iconUrl": "u", "revision": "r"])])])
        #expect(work.item("h/s/1")?.agent == true)
    }
}
