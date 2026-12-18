#if DEBUG
import OutpostModel
import OutpostTransport
import OutpostWire
import SwiftUI

/// Debug-only: every state an Activity card can show.
struct ActivityCardsGallery: View {
    var body: some View {
        PageScroll(maxWidth: OPSize.readable) {
            ActivityCards {
                ForEach(Self.cases, id: \.label) { item in
                    VStack(alignment: .leading, spacing: 4) {
                        GalleryLabel(item.label)
                        ActivityCardView(row: item.row, now: .now, flagged: item.flagged, pinned: item.pinned, unread: item.unread) {}
                    }
                }
            }
        }
        .navigationTitle("Activity cards")
        .gallerySearch()
        .navigationBarTitleDisplayMode(.inline)
    }

    struct Case {
        let label: String
        let row: ActivityRow
        var flagged = false
        var pinned = false
        var unread = false
    }

    private static func at(_ seconds: TimeInterval) -> String {
        ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(seconds))
    }

    private static func row(_ title: String, status: String, stale: Bool = false, machine: String = "studio",
                            _ extra: [String: JSONValue] = [:]) -> ActivityRow {
        var json: [String: JSONValue] = [
            "id": .string(title), "harness": "claude", "cwd": "/Users/me/outpost", "mode": "ask", "plan": .bool(false),
            "status": .string(status), "backgroundTasks": .array([]), "external": .bool(false),
            "createdAt": .string(at(-3600)), "updatedAt": .string(at(-120)),
        ]
        json.merge(extra) { $1 }
        let session = try! JSONValue.object(json).decode(Session.self)
        return ActivityRow(hostId: "h", machine: machine, stale: stale, session: session, title: title, folder: "/Users/me/outpost")
    }

    private static let repo: JSONValue = .object(["root": "/Users/me/outpost", "github": "andyjmorgan/outpost", "branch": "main"])
    private static func pull(_ n: Int, _ state: String) -> JSONValue {
        .object(["number": .number(Double(n)), "repo": "andyjmorgan/outpost", "state": .string(state), "title": "Groups"])
    }
    private static func request(_ kind: String) -> JSONValue { .object(["id": "r", "kind": .string(kind), "createdAt": .string(at(-60))]) }
    private static func task(_ id: String) -> JSONValue { .object(["id": .string(id), "kind": "shell", "title": "npm test", "startedAt": .string(at(-30))]) }

    static let cases: [Case] = [
        Case(label: "working", row: row("Groups on Activity", status: "running", ["repositories": .array([repo]), "pullRequests": .array([pull(435, "open")])])),
        Case(label: "approval", row: row("Ship build 76", status: "waiting", ["pendingRequest": request("command")])),
        Case(label: "question", row: row("Pick a palette", status: "waiting", ["pendingRequest": request("question")])),
        Case(label: "plan", row: row("Refactor the relay", status: "waiting", ["pendingRequest": request("plan")])),
        Case(label: "failed", row: row("Fix the flaky test", status: "failed")),
        Case(label: "usage limit", row: row("Long review", status: "failed", ["lastError": .object(["class": "usage_limit", "message": "m"])])),
        Case(label: "background tasks", row: row("Run the suite", status: "idle", ["backgroundTasks": .array([task("a"), task("b")])])),
        Case(label: "many repositories and PRs", row: row("Cross-repo change", status: "idle", [
            "repositories": .array([repo, repo, repo]), "pullRequests": .array([pull(431, "merged"), pull(433, "open"), pull(436, "open")]),
        ])),
        Case(label: "reminder due", row: row("Check the rollout", status: "idle", ["reminder": .object(["at": .string(at(3600))])])),
        Case(label: "reminder gone off", row: row("Check the rollout", status: "idle", ["reminder": .object(["at": .string(at(-60)), "firedAt": .string(at(-60))])])),
        Case(label: "unread", row: row("Review the relay change", status: "idle", ["unread": .bool(true)]), unread: true),
        Case(label: "flagged and pinned", row: row("Release notes", status: "idle"), flagged: true, pinned: true),
        Case(label: "worktree setup", row: row("New worktree", status: "starting", ["preparation": .object([
            "phase": "checkout", "key": "k", "attempt": "1", "branch": "b", "from": "main", "startedAt": .string(at(-20)), "reportedAt": .string(at(-5)),
            "done": .number(1), "total": .number(2),
        ])])),
        Case(label: "setup failed", row: row("New worktree", status: "starting", ["preparation": .object([
            "phase": "failed", "key": "k", "attempt": "1", "branch": "b", "from": "main", "startedAt": .string(at(-20)), "reportedAt": .string(at(-5)),
        ])])),
        Case(label: "reconnecting", row: row("Working offline", status: "running", stale: true)),
        Case(label: "complete", row: row("Done and dusted", status: "idle", ["archivedAt": .string(at(-600))])),
        Case(label: "very long text", row: row(String(repeating: "A very long session title ", count: 4), status: "idle",
                                               machine: "a-machine-with-a-very-long-name-indeed", ["repositories": .array([repo])])),
        Case(label: "no repository", row: row("Scratch", status: "idle")),
    ]
}
#endif
