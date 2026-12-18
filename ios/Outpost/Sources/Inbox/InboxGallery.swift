#if DEBUG
import OutpostModel
import OutpostTransport
import OutpostWire
import SwiftUI

/// Debug-only: every state an Inbox row can show.
struct InboxGallery: View {
    @Environment(\.op) private var c

    var body: some View {
        List {
            ForEach(Self.cases, id: \.label) { item in
                Section {
                    InboxRow(entry: item.entry, row: item.row, now: .now) {}
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                } header: {
                    GalleryLabel(item.label)
                }
            }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .background(c.background)
        .navigationTitle("Inbox gallery")
        .gallerySearch()
        .navigationBarTitleDisplayMode(.inline)
    }

    struct Case {
        let label: String
        let entry: InboxEntry
        var row: ActivityRow?
    }

    private static func at(_ seconds: TimeInterval) -> String {
        ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(seconds))
    }

    private static func entry(_ title: String?, _ body: String, read: Bool = false, reminder: Bool = false, steer: Bool = false,
                              machine: String = "studio") -> InboxEntry {
        InboxEntry(hostId: "h", machine: machine, note: InboxNote(
            id: title ?? body, sessionId: "s", kind: steer ? .steer : .info, title: title, body: body,
            reason: reminder ? .reminder : nil, createdAt: at(-1800), readAt: read ? at(-60) : nil))
    }

    private static func row(_ title: String, status: String = "idle") -> ActivityRow {
        let json: [String: JSONValue] = [
            "id": "s", "harness": "claude", "cwd": "/Users/me/outpost", "mode": "ask", "plan": .bool(false),
            "status": .string(status), "backgroundTasks": .array([]), "external": .bool(false),
            "createdAt": .string(at(-3600)), "updatedAt": .string(at(-120)),
        ]
        let session = try! JSONValue.object(json).decode(Session.self)
        return ActivityRow(hostId: "h", machine: "studio", stale: false, session: session, title: title, folder: "~/outpost")
    }

    static let cases: [Case] = [
        Case(label: "unread note", entry: entry("Shipped: relay memory guard", "What changed: the relay refuses new sockets near its **memory limit**, so a pod is no longer killed."),
             row: row("Relay memory guard")),
        Case(label: "read note", entry: entry("Design: questions in the Inbox", "The design is up as a draft PR. Nothing is built yet.", read: true),
             row: row("Inbox questions")),
        Case(label: "no title", entry: entry(nil, "Agent v0.1.603 is out to every machine."), row: row("DevOps")),
        Case(label: "still working", entry: entry("Halfway there", "Tests pass; now updating the docs."), row: row("Docs sweep", status: "running")),
        Case(label: "reminder", entry: entry(nil, "Check the rollout", reminder: true), row: row("Check the rollout")),
        Case(label: "needs you", entry: entry("Ready to merge?", "CI passed on all three platforms.", steer: true), row: row("Release 1.1")),
        Case(label: "session gone", entry: entry("Cleanup done", "Removed 4 stale worktrees.", read: true)),
        Case(label: "very long text", entry: entry(String(repeating: "A very long note title ", count: 4),
                                                   String(repeating: "A long preview that keeps going. ", count: 12),
                                                   machine: "a-machine-with-a-very-long-name-indeed"), row: row("Long")),
    ]
}
#endif
