import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport
@testable import OutpostWire

@MainActor
struct ActivityGroupsTests {
    func row(_ id: String, status: String = "idle", archived: Bool = false) -> ActivityRow {
        var s = session(id, status: status, updated: "2026-12-01T00:00:00Z")
        if archived { s.archivedAt = "2026-12-02T00:00:00Z" }
        return ActivityRow(hostId: "h", machine: "H", stale: false, session: s, title: id, folder: "")
    }

    let groups = [ActivityGroup(id: "grp_b", name: "Beta"), ActivityGroup(id: "grp_a", name: "Alpha"), ActivityGroup(id: "grp_e", name: "Empty")]

    @Test func groupsComeInTheAccountsOrderBetweenUngroupedAndComplete() {
        let rows = [row("1"), row("2", status: "running"), row("3"), row("4", archived: true)]
        let members = ["h/1": "grp_a", "h/2": "grp_b", "h/4": "grp_a", "h/9": "grp_gone"]
        let sections = ActivitySections.byGroups(rows, groups: groups, members: members) { $0 }
        #expect(sections.map(\.id) == ["ungrouped", "grp_b", "grp_a", "grp_e", "complete"])
        #expect(sections[0].rows.map(\.session.id) == ["3"])
        #expect(sections[0].bare)
        #expect(sections[2].rows.map(\.session.id) == ["1"])
        #expect(sections[3].foldedByDefault)
        #expect(!sections[2].foldedByDefault)
        #expect(sections[4].rows.map(\.session.id) == ["4"])
    }

    @Test func aMembershipInAGoneGroupCountsAsNone() {
        let sections = ActivitySections.byGroups([row("1")], groups: groups, members: ["h/1": "grp_gone"]) { $0 }
        #expect(sections[0].rows.map(\.session.id) == ["1"])
    }

    @Test func theSidebarDropsEmptyGroupsAndCapsRowsOutsideFoldedGroups() {
        let rows = (1...6).map { row("\($0)") }
        let members = ["h/1": "grp_a", "h/2": "grp_a", "h/3": "grp_b", "h/4": "grp_b"]
        let all = ActivitySections.sidebar(rows, groups: groups, members: members, folded: { _ in false })
        #expect(all.map(\.id) == ["ungrouped", "grp_b", "grp_a"])
        let capped = ActivitySections.sidebar(rows, groups: groups, members: members, folded: { $0.id == "grp_b" }, limit: 3)
        #expect(capped.map(\.id) == ["ungrouped", "grp_b", "grp_a"])
        #expect(capped.map(\.rows.count) == [2, 2, 1])
    }

    @Test func foldsFollowTheGroupThenThePreferenceThenTheDefault() {
        var group = ActivitySection(id: "grp_a", label: "Alpha", rows: [], group: groups[1], foldedByDefault: true)
        #expect(ActivitySections.isFolded(group, folded: [:]))
        group.group?.folded = false
        #expect(!ActivitySections.isFolded(group, folded: ["grp_a": true]))
        let complete = ActivitySection(id: "complete", label: "Complete", rows: [], foldedByDefault: true)
        #expect(!ActivitySections.isFolded(complete, folded: ["complete": false]))
        #expect(ActivitySections.isFolded(complete, folded: [:]))
    }

    @Test func namesAreTrimmedAndBounded() {
        #expect(ActivitySections.name("  Launch  ") == "Launch")
        #expect(ActivitySections.name("   ") == nil)
        #expect(ActivitySections.name(String(repeating: "x", count: 65)) == nil)
        #expect(ActivitySections.name("a\nb") == nil)
    }

    final class Calls: @unchecked Sendable {
        var members: [(String, String, String?)] = []
        var order: [[String]] = []
        var fail: Error?
    }

    func store(_ calls: Calls) async -> GroupsStore {
        let groups = groups
        let s = GroupsStore(backend: .init(
            list: { ActivityGroups(groups: groups, members: [ActivityGroupMember(groupId: "grp_b", hostId: "h", sessionId: "1")]) },
            create: { name, _ in ActivityGroup(id: "grp_new", name: name) },
            rename: { g, name in var g = g; g.name = name; return g },
            delete: { _ in },
            order: { ids in calls.order.append(ids); if let fail = calls.fail { throw fail } },
            fold: { _, _ in },
            member: { h, s, g in calls.members.append((h, s, g)); if let fail = calls.fail { throw fail } }))
        await s.reload()
        return s
    }

    @Test func aRefusedMoveGoesBackAndSaysWhy() async {
        let calls = Calls()
        let s = await store(calls)
        calls.fail = RelayStatusError(status: 404, body: "")
        await #expect(throws: GroupsError("That group or session is no longer there.")) {
            try await s.setMember(row("1"), groupId: "grp_a")
        }
        #expect(s.group(of: row("1")) == "grp_b")
    }

    @Test func aReorderShowsAtOnceAndANewGroupGoesFirst() async throws {
        let calls = Calls()
        let s = await store(calls)
        try await s.setOrder(["grp_e", "grp_a", "grp_b"])
        #expect(s.groups.map(\.id) == ["grp_e", "grp_a", "grp_b"])
        try await s.create("New", requestKey: UUID())
        #expect(s.groups.first?.id == "grp_new")
    }

    final class Reads: @unchecked Sendable { var count = 0 }

    @Test func aChangeElsewhereIsReadAgainOnceTheGroupsAreShown() async throws {
        let reads = Reads()
        let center = NotificationCenter()
        let groups = groups
        let s = GroupsStore(backend: .init(
            list: { reads.count += 1; return ActivityGroups(groups: groups, members: []) },
            create: { name, _ in ActivityGroup(id: "grp_new", name: name) },
            rename: { g, _ in g },
            delete: { _ in },
            order: { _ in },
            fold: { _, _ in },
            member: { _, _, _ in }), changes: center)
        // Nothing shows them yet: nothing is read.
        center.post(name: .outpostGroupsChanged, object: nil)
        try await Task.sleep(for: .milliseconds(100))
        #expect(reads.count == 0)
        await s.reload()
        #expect(reads.count == 1)
        center.post(name: .outpostGroupsChanged, object: nil)
        for _ in 0..<200 where reads.count < 2 { try await Task.sleep(for: .milliseconds(10)) }
        #expect(reads.count == 2)
    }

    @Test func aForkJoinsItsSourcesGroup() async {
        let calls = Calls()
        let s = await store(calls)
        await s.joinSource(hostId: "h", from: "1", to: "2")
        #expect(s.members["h/2"] == "grp_b")
        #expect(calls.members.first?.2 == "grp_b")
        await s.joinSource(hostId: "h", from: "9", to: "10")
        #expect(s.members["h/10"] == nil)
    }

    @Test func aNoteReadsLikeTheWebs() {
        let n = try! JSONDecoder().decode(OperatorNoticeParams.self, from: Data(#"{"id":"n1","sessionId":"1","kind":"info","at":"2026-12-12T10:00:00Z"}"#.utf8))
        let note = AgentNotes.note(n, hostId: "h", machine: "H", row: row("1"))
        #expect(note.title == "1")
        #expect(note.body == "Sent you a note")
        #expect(!note.steer)
        let notes = AgentNotes(defaults: UserDefaults(suiteName: UUID().uuidString)!)
        notes.remember(note)
        notes.remember(note)
        #expect(notes.notes.count == 1)
        notes.dismiss("n1")
        #expect(notes.notes.isEmpty)
    }
}
