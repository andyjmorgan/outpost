#if DEBUG
import OutpostModel
import OutpostTransport
import OutpostWire
import SwiftUI

/// Debug-only: every state of the background work strip and list.
struct BackgroundWorkGallery: View {
    @Environment(\.op) private var c

    var body: some View {
        List {
            Section {
                VStack(alignment: .leading, spacing: 4) {
                    GalleryLabel("strip")
                    BackgroundWorkStrip(work: Self.busy) {}
                }
                VStack(alignment: .leading, spacing: 4) {
                    GalleryLabel("strip, one machine")
                    BackgroundWorkStrip(work: Self.single) {}
                }
                VStack(alignment: .leading, spacing: 8) {
                    GalleryLabel("rows")
                    ForEach(Self.rows) { entry in
                        VStack(alignment: .leading, spacing: 2) {
                            Text(entry.label).opFont(.caption2).foregroundStyle(c.faintForeground)
                            BackgroundWorkRow(item: entry.item, now: .now, stopping: entry.label == "stopping")
                        }
                    }
                }
            }
            .listRowBackground(c.card)
            Section("List") {
                NavigationLink("By machine, recent folded") { list(Self.busy) }
                NavigationLink("Recent open") { list(Self.busy, recentOpen: true) }
                NavigationLink("Empty, with recent") { list(Self.ended) }
                NavigationLink("Empty") { list(BackgroundWork(rows: [])) }
            }
            .listRowBackground(c.card)
        }
        .outpostForm(c)
        .navigationTitle("Background work")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func list(_ work: BackgroundWork, recentOpen: Bool = false) -> some View {
        BackgroundWorkList(work: work, preview: true, recentOpen: recentOpen, stop: { _ in })
            .navigationTitle("Background")
            .navigationBarTitleDisplayMode(.inline)
    }

    private static func at(_ seconds: TimeInterval) -> String {
        ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(seconds))
    }

    private static func task(_ id: String, _ kind: String, _ title: String, started: TimeInterval?,
                             _ extra: [String: JSONValue] = [:]) -> JSONValue {
        var t: [String: JSONValue] = ["id": .string(id), "kind": .string(kind), "title": .string(title), "canStop": .bool(true)]
        if let started { t["startedAt"] = .string(at(started)) }
        t.merge(extra) { $1 }
        return .object(t)
    }

    private static func row(_ host: String, _ machine: String, _ title: String, tasks: [JSONValue],
                            recent: [JSONValue] = []) -> ActivityRow {
        let json: [String: JSONValue] = [
            "id": .string(title), "harness": "claude", "cwd": "/Users/me/outpost", "mode": "ask", "plan": .bool(false),
            "status": "running", "backgroundTasks": .array(tasks), "recentTasks": .array(recent), "external": .bool(false),
            "createdAt": .string(at(-3600)), "updatedAt": .string(at(-60)),
        ]
        let session = try! JSONValue.object(json).decode(Session.self)
        return ActivityRow(hostId: host, machine: machine, stale: false, session: session, title: title, folder: "/Users/me/outpost")
    }

    private static let recent: [JSONValue] = [
        task("v", "command", "go vet ./...", started: -400, ["status": "completed", "exitCode": .number(0), "endedAt": .string(at(-388))]),
        task("p", "command", "pytest tests/e2e -x", started: -900, ["status": "failed", "exitCode": .number(1), "endedAt": .string(at(-777))]),
        task("d", "command", "docker compose up db", started: -1200, ["status": "unknown"]),
        task("s", "command", "npm run storybook", started: -1500, ["status": "stopped", "endedAt": .string(at(-1300))]),
    ]

    static let busy = BackgroundWork(rows: [
        row("h1", "minigpu", "Relay held bytes", tasks: [
            task("1", "command", "go test ./internal/server/...", started: -372, ["output": "ok  internal/server/mesh  4.112s"]),
            task("2", "subagent", "Review the relay diff", started: -220,
                 ["agentType": "code-reviewer", "lastTool": "Read", "tools": .number(14)]),
        ], recent: recent),
        row("h2", "studio-mac", "Usage dialog", tasks: [
            task("3", "command", "npm run dev", started: -2520, ["output": "ready in 812 ms"]),
        ]),
        row("h3", "build-box", "CI flakes", tasks: [
            task("4", "subagent", "Find the flaky Windows tests", started: -531,
                 ["agentType": "Explore", "lastTool": "Grep", "tools": .number(31)]),
            task("5", "command", "make bench", started: nil, ["canStop": .bool(false)]),
        ]),
    ])

    static let single = BackgroundWork(rows: [row("h1", "minigpu", "Relay held bytes", tasks: [
        task("1", "command", "go test ./...", started: -12),
    ])])

    static let ended = BackgroundWork(rows: [row("h1", "minigpu", "Relay held bytes", tasks: [], recent: recent)])

    struct Entry: Identifiable {
        let label: String
        let item: BackgroundWorkItem
        var id: String { label }
    }

    static var rows: [Entry] {
        let all = busy.machines.flatMap(\.items) + busy.recent
        func pick(_ id: String) -> BackgroundWorkItem { all.first { $0.task.id == id }! }
        return [
            Entry(label: "command, latest line", item: pick("1")),
            Entry(label: "subagent, last tool", item: pick("2")),
            Entry(label: "no start, can't stop", item: pick("5")),
            Entry(label: "stopping", item: pick("3")),
            Entry(label: "done", item: pick("v")),
            Entry(label: "failed, exit code", item: pick("p")),
            Entry(label: "outcome unknown", item: pick("d")),
            Entry(label: "stopped", item: pick("s")),
        ]
    }
}
#endif
