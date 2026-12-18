import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport

private func note(_ id: String, at: String, read: String? = nil, session: String? = nil) -> InboxNote {
    InboxNote(id: id, sessionId: session, kind: .info, body: "Body \(id)", createdAt: at, readAt: read)
}

@MainActor
struct InboxTests {
    let now = Timestamp.parse("2026-12-18T12:00:00Z")!

    @Test func readNotesLeaveAfterSevenDays() {
        #expect(Inbox.visible(note("a", at: "2026-12-01T00:00:00Z"), now: now))
        #expect(Inbox.visible(note("b", at: "2026-12-01T00:00:00Z", read: "2026-12-12T12:00:01Z"), now: now))
        #expect(!Inbox.visible(note("c", at: "2026-12-01T00:00:00Z", read: "2026-12-11T12:00:00Z"), now: now))
    }

    @Test func itemsAreNewestFirstAndUnreadCanBeAlone() {
        let entries = [
            InboxEntry(hostId: "a", machine: "studio", note: note("1", at: "2026-12-18T09:00:00Z", read: "2026-12-18T10:00:00Z")),
            InboxEntry(hostId: "b", machine: "laptop", note: note("2", at: "2026-12-18T11:00:00Z")),
            InboxEntry(hostId: "a", machine: "studio", note: note("3", at: "2026-12-18T10:00:00Z")),
        ]
        #expect(Inbox.items(entries, now: now).map(\.note.id) == ["2", "3", "1"])
        #expect(Inbox.items(entries, unreadOnly: true, now: now).map(\.note.id) == ["2", "3"])
        #expect(Inbox.unreadCount(entries, now: now) == 2)
    }

    @Test func previewDropsMarkdown() {
        #expect(Inbox.preview("# Done\n\nSee [the PR](https://x) and `main`.\n```\ncode\n```\n![img](a.png)") == "Done See the PR and main.")
        #expect(Inbox.preview(String(repeating: "a", count: 300)).count == 200)
    }

    @Test func replyQuotesTheNote() {
        #expect(Inbox.reply(note: "Ready to merge?\r\n\nCI passed", reply: " Yes ") == "> Ready to merge?\n>\n> CI passed\n\nYes")
        #expect(Inbox.reply(note: "  ", reply: "Yes") == "Yes")
    }

    @Test func onlyIdleWorkersAreUnread() throws {
        var s = session("s", status: "idle", updated: "2026-12-18T10:00:00Z")
        s.unread = true
        #expect(s.unreadWorker)
        s.status = "running"
        #expect(!s.unreadWorker)
        s.status = "idle"
        s.archivedAt = "2026-12-18T11:00:00Z"
        #expect(!s.unreadWorker)
    }

    @Test func anUnreadIdleWorkerSaysUnreadAndRanksAfterPinsAndReminders() throws {
        var s = session("s", status: "idle", updated: "2026-12-18T10:00:00Z")
        s.unread = true
        #expect(SessionDisplayState(s, unread: true).label == "Unread")
        #expect(SessionDisplayState(s, unread: true).tone == .info)
        #expect(SessionDisplayState(s).label == "Idle")

        let row = { (id: String, unread: Bool) -> ActivityRow in
            var s = session(id, status: "idle", updated: "2026-12-18T10:00:00Z")
            s.unread = unread
            return ActivityRow(hostId: "a", machine: "m", stale: false, session: s, title: id, folder: "~")
        }
        let marks = SessionMarks(defaults: UserDefaults(suiteName: UUID().uuidString)!)
        let rows = [row("read", false), row("unread", true)]
        #expect(marks.ranked(rows).map(\.title) == ["read", "unread"])
        #expect(marks.ranked(rows, unread: true).map(\.title) == ["unread", "read"])
    }

    @Test func storeFollowsEachMachinesNotes() async {
        let a = FakeMachine(hostId: "a", sessions: [])
        a.capabilities.append("inbox.watch")
        a.notes = [note("1", at: "2026-12-18T09:00:00Z")]
        let b = FakeMachine(hostId: "b", sessions: [])
        b.notes = [note("ignored", at: "2026-12-18T09:00:00Z")]
        let store = ActivityStore(backend: FakeBackend([a, b]))
        await store.load()
        await until { store.notes.count == 1 }
        #expect(store.notes.first?.machine == "studio-a")
        #expect(store.hosts.first { $0.hostId == "a" }?.inbox == true)
        #expect(store.hosts.first { $0.hostId == "b" }?.inbox == false)

        a.push("inbox.events", InboxEventsParams(sub: "i-a", events: [
            InboxEvent(type: .noteAdded, id: "2", note: note("2", at: "2026-12-18T10:00:00Z")),
            InboxEvent(type: .noteRemoved, id: "1"),
        ]))
        await until { store.notes.map(\.note.id) == ["2"] }
        #expect(store.notes.map(\.note.id) == ["2"])
    }
}
