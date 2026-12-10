import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostWire

struct ActivityFilterTests {
    func row(_ id: String, host: String, repos: [String] = []) -> ActivityRow {
        var s = session(id, status: "idle", updated: "2026-12-01T00:00:00Z")
        s.repositories = repos.map { try! JSONValue.object(["github": .string($0)]).decode(SessionRepository.self) }
        return ActivityRow(hostId: host, machine: host.uppercased(), stale: false, session: s, title: id, folder: "")
    }

    var rows: [ActivityRow] {
        [row("a1", host: "a", repos: ["Acme/Web"]), row("a2", host: "a"),
         row("b1", host: "b", repos: ["acme/api", "acme/web"]), row("b2", host: "b", repos: ["other/web"])]
    }

    @Test func anyChoiceWithinACategoryAndBothCategoriesTogether() {
        #expect(ActivityFilter().apply(rows).map(\.session.id) == ["a1", "a2", "b1", "b2"])
        #expect(ActivityFilter(machines: ["a"]).apply(rows).map(\.session.id) == ["a1", "a2"])
        #expect(ActivityFilter(repositories: ["acme/web", "other/web"]).apply(rows).map(\.session.id) == ["a1", "b1", "b2"])
        #expect(ActivityFilter(machines: ["b"], repositories: ["acme/web"]).apply(rows).map(\.session.id) == ["b1"])
        #expect(ActivityFilter(repositories: [ActivityFilter.noRepository]).apply(rows).map(\.session.id) == ["a2"])
    }

    @Test func choicesComeFromEveryRowAndKeepWhatIsChosen() {
        let options = ActivityFilter.options(rows, hosts: [], selected: ActivityFilter(machines: ["gone"], repositories: ["x/y"]))
        #expect(options.machines.map(\.id) == ["a", "b", "gone"])
        #expect(options.machines.last?.detail == "Unavailable")
        #expect(options.repositories.map(\.id) == ["acme/api", "acme/web", "other/web", "x/y", ActivityFilter.noRepository])
        #expect(options.repositories.first?.detail == "acme")
    }

    @Test func flaggedOnlyKeepsTheFlaggedAndCountsAsAFilter() {
        let flagged = ActivityFilter(machines: ["b"], flagged: true)
        #expect(flagged.apply(rows) { $0.session.id != "b2" }.map(\.session.id) == ["b1"])
        #expect(flagged.count == 2)
        #expect(!ActivityFilter(flagged: true).isEmpty)
    }

    @MainActor @Test func pinsLeadThenFiredRemindersAndMarksAreKeptOnTheDevice() throws {
        let defaults = try #require(UserDefaults(suiteName: "marks-\(UUID())"))
        var fired = rows[3]
        fired.session.reminder = SessionReminder(at: "2026-12-01T09:00:00Z", firedAt: "2026-12-01T09:00:00Z")
        let all = [rows[0], rows[1], rows[2], fired]
        let marks = SessionMarks(defaults: defaults)
        marks.set(all[2], pinned: true)
        marks.set(all[1], flagged: true)
        #expect(marks.ranked(all).map(\.session.id) == ["b1", "b2", "a1", "a2"])
        #expect(SessionMarks(defaults: defaults).flagged(all[1]))
        marks.set(all[1], flagged: false)
        marks.set(all[2], pinned: false)
        #expect(SessionMarks(defaults: defaults).marks.isEmpty)
    }
}
