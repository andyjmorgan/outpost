import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport

struct AgentScheduleTests {
    let dublin = TimeZone(identifier: "Europe/Dublin")!

    func at(_ text: String) -> Date { Schedules.instant(text)! }

    @Test func untouchedSchedulesStayUnderTheirOriginalGrant() throws {
        let saved: [AgentSchedule?] = [nil, .daily(time: "02:00", zone: "Europe/Dublin"),
                                       .interval(at: "2020-03-11T00:00:11.123Z", hours: 4)]
        for zone in [dublin, TimeZone.gmt] {
            for schedule in saved {
                let draft = ScheduleDraft(saved: schedule, timeZone: zone)
                #expect(try Schedules.change(draft, saved: schedule, timeZone: zone) == .unchanged)
            }
        }
    }

    @Test func assignmentOnlyEditsKeepTheStoredInstantAndOffIsCancellation() throws {
        let saved = AgentSchedule.interval(at: "2099-10-25T01:30:42.123456+01:00", hours: 3)
        var draft = ScheduleDraft(saved: saved, timeZone: dublin)
        draft.task = "Write the report."
        #expect(try Schedules.change(draft, saved: saved, timeZone: dublin)
            == .set(.interval(at: "2099-10-25T01:30:42.123456+01:00", hours: 3, task: "Write the report.")))
        draft.kind = .off
        #expect(try Schedules.change(draft, saved: saved, timeZone: dublin) == .cancel)
    }

    @Test func compactAfterAloneIsAChange() throws {
        let saved = AgentSchedule.daily(time: "09:00", zone: "Europe/Dublin")
        var draft = ScheduleDraft(saved: saved, compactAfter: true, timeZone: dublin)
        #expect(try Schedules.change(draft, saved: saved, savedCompact: true, timeZone: dublin) == .unchanged)
        draft.compactAfter = false
        #expect(try Schedules.change(draft, saved: saved, savedCompact: true, timeZone: dublin) == .set(.daily(time: "09:00", zone: "Europe/Dublin", task: "")))
    }

    @Test func aOneTimeScheduleFromAnOlderMachineShowsAsOffAndIsLeftAlone() throws {
        let legacy = AgentSchedule(AgentScheduleSpec(kind: "once", at: "2099-10-25T01:30:00Z"))
        #expect(legacy == nil)
        let draft = ScheduleDraft(saved: legacy, timeZone: dublin)
        #expect(draft.kind == .off)
        #expect(try Schedules.change(draft, saved: legacy, timeZone: dublin) == .unchanged)
    }

    @Test func listsWakesAndTheOneWakeOfAnOlderMachine() {
        let wakes = [AgentWake(id: "w1", at: "2099-01-01T00:00:00Z", message: "Check.")]
        #expect(Schedules.pendingWakes(AgentScheduleState(revision: "", wakes: wakes)) == wakes)
        #expect(Schedules.pendingWakes(AgentScheduleState(revision: "", wakes: [], wakeAt: "2099-01-01T00:00:00Z"))
            == [AgentWake(id: "", at: "2099-01-01T00:00:00Z")])
        #expect(Schedules.pendingWakes(AgentScheduleState(revision: "", wakes: [])).isEmpty)
    }

    @Test func typedClockTimes() {
        for (input, expected) in [("2pm", "14:00"), ("2:15 PM", "14:15"), ("12am", "00:00"), ("1430", "14:30"), ("930", "09:30"), ("9", "09:00")] {
            #expect(Schedules.clockTime(input) == expected, "\(input)")
        }
        for input in ["", "24:00", "13pm", "2:80", "2:3", "90", "now", "１２:００"] {
            #expect(Schedules.clockTime(input) == nil, "\(input)")
        }
    }

    @Test func runningIntervalsKeepTheirAnchorAndPreviewSlotsAfterDowntime() throws {
        let saved = AgentSchedule.interval(at: "2026-03-28T22:00:40.123456Z", hours: 6, task: "Review")
        let now = at("2026-03-29T04:30:00Z")
        let draft = ScheduleDraft(saved: saved, timeZone: dublin)
        #expect(try Schedules.change(draft, saved: saved, now: now, timeZone: dublin) == .unchanged)
        var five = draft
        five.hours = "5"
        #expect(try Schedules.change(five, saved: saved, now: now, timeZone: dublin)
            == .set(.interval(at: "2026-03-28T22:00:40.123456Z", hours: 5, task: "Review")))
        #expect(Schedules.upcomingRuns(at: "2026-03-28T22:00:40.123456Z", hours: 6, now: now).map(Schedules.isoString) == [
            "2026-03-29T10:00:40.123Z", "2026-03-29T16:00:40.123Z", "2026-03-29T22:00:40.123Z",
        ])
        #expect(throws: ScheduleProblem.past) { try Schedules.change(draft, saved: nil, now: now, timeZone: dublin) }
        for hours in ["0", "-1", "1.5", "", "1e8", "99999999999999999999"] {
            var bad = draft
            bad.hours = hours
            #expect(throws: ScheduleProblem.hours) { try Schedules.change(bad, saved: saved, now: now, timeZone: dublin) }
        }
    }

    @Test func newSchedulesFromTheDraft() throws {
        let now = at("2026-12-02T10:00:00Z")
        var draft = ScheduleDraft(saved: nil, now: now, timeZone: dublin)
        #expect(draft.kind == .off)
        #expect(draft.date == "2026-12-02")
        #expect(draft.firstTime == "10:10")
        #expect(draft.zone == "Europe/Dublin")
        #expect(try Schedules.change(draft, saved: nil, now: now, timeZone: dublin) == .unchanged)

        draft.kind = .interval
        draft.firstTime = "2pm"
        #expect(try Schedules.change(draft, saved: nil, now: now, timeZone: dublin)
            == .set(.interval(at: "2026-12-02T14:00:00.000Z", hours: 6, task: "")))

        draft.date = "2026-12-03"
        draft.firstTime = "9"
        draft.hours = "2"
        #expect(try Schedules.change(draft, saved: nil, now: now, timeZone: dublin)
            == .set(.interval(at: "2026-12-03T09:00:00.000Z", hours: 2, task: "")))

        draft.kind = .daily
        draft.time = "7:30pm"
        #expect(try Schedules.change(draft, saved: nil, now: now, timeZone: dublin)
            == .set(.daily(time: "19:30", zone: "Europe/Dublin", task: "")))

        draft.time = "noon"
        #expect(throws: ScheduleProblem.time) { try Schedules.change(draft, saved: nil, now: now, timeZone: dublin) }
    }

    @Test func aSkippedWallTimeIsRefused() {
        var draft = ScheduleDraft(saved: nil, now: at("2027-03-01T00:00:00Z"), timeZone: dublin)
        draft.kind = .interval
        draft.date = "2027-03-28"
        draft.firstTime = "01:30"
        #expect(throws: ScheduleProblem.missing) {
            try Schedules.change(draft, saved: nil, now: at("2027-03-01T00:00:00Z"), timeZone: dublin)
        }
    }

    @Test func instantsReadAsABrowserDoes() {
        #expect(Schedules.isoString(at("2099-10-25T01:30:42.123456+01:00")) == "2099-10-25T00:30:42.123Z")
        #expect(Schedules.isoString(at("2020-03-11T00:00:11Z")) == "2020-03-11T00:00:11.000Z")
        #expect(Schedules.isoString(at("2020-03-10T19:00:11.5-05:00")) == "2020-03-11T00:00:11.500Z")
        #expect(Schedules.instant("2020-03-11 00:00:11Z") == nil)
    }

    @Test func specsRoundTrip() {
        for schedule: AgentSchedule in [.interval(at: "a", hours: 1, task: "t"), .daily(time: "09:00", zone: "UTC"), .interval(at: "b", hours: 3)] {
            #expect(AgentSchedule(schedule.spec) == schedule)
        }
        #expect(AgentSchedule(AgentScheduleSpec(kind: "weekly")) == nil)
    }
}

struct AgentProfileFormTests {
    func session(_ extra: [String: JSONValue] = [:]) -> Session {
        var json: [String: JSONValue] = [
            "id": "s", "harness": "claude", "cwd": "/w", "mode": "ask", "plan": .bool(false), "status": "idle",
            "backgroundTasks": .array([]), "external": .bool(false), "createdAt": "x", "updatedAt": "x",
        ]
        json.merge(extra) { $1 }
        return try! JSONValue.object(json).decode(Session.self)
    }

    @Test func runSettingsComeFromTheDefinitionElseTheSession() {
        let watched = session(["mode": "auto", "plan": .bool(true), "model": "opus", "effort": "high"])
        let old = AgentProfileForm(definition: AgentProfile(prompt: " p\n", name: "Navi", job: "Ship", harness: .claude), session: watched, machine: "h")
        #expect(old == AgentProfileForm(name: "Navi", job: "Ship", machine: "h", harness: "claude", model: "opus", mode: "auto",
                                        plan: true, prompt: " p\n", effort: "high"))
        let new = AgentProfileForm(definition: AgentProfile(prompt: "p", name: "Navi", job: "Ship", iconUrl: "https://x/i.svg", iconColor: "#538ecd",
                                                            harness: .claude, mode: .ask, plan: false), session: watched, machine: "h")
        #expect(new.model == "")
        #expect(new.mode == "ask")
        #expect(new.plan == false)
        #expect(new.iconUrl == "https://x/i.svg")
        #expect(new.params(id: "navi", revision: nil).iconColor == "#538ecd")
        #expect(new.effort == "high")
    }

    @Test func workingFolderIsOptionalAndClearingItResetsHome() {
        var form = AgentProfileForm(definition: AgentProfile(prompt: "Review", cwd: "/work/client"), session: session(), machine: "h")
        #expect(form.params(id: "navi", revision: "r1").cwd == "/work/client")
        form.cwd = ""
        #expect(form.params(id: "navi", revision: "r1").cwd == "")
        #expect(AgentProfileForm().params(id: "navi", revision: nil).cwd == nil)
    }

    @Test func trimsEverythingButThePrompt() {
        let form = AgentProfileForm(name: " Navi ", job: "\tShip\n", machine: "h", model: " m ", iconUrl: " https://a ", prompt: "  keep \n")
        #expect(form.trimmed == AgentProfileForm(name: "Navi", job: "Ship", machine: "h", model: "m", iconUrl: "https://a", prompt: "  keep \n"))
        #expect(form.complete)
        #expect(!AgentProfileForm(name: "N", job: "J", machine: "h", prompt: " \n ").complete)
        #expect(!AgentProfileForm(name: " ", job: "J", machine: "h", prompt: "p").complete)
        #expect(!AgentProfileForm(name: "N", job: "J", prompt: "p").complete)
    }

    @Test func iconUrls() {
        #expect(AgentProfileForm().iconUrlValid)
        #expect(AgentProfileForm(iconUrl: "https://example.com/a.png").iconUrlValid)
        #expect(AgentProfileForm(iconUrl: "HTTP://x").iconUrlValid)
        #expect(!AgentProfileForm(iconUrl: "ftp://x").iconUrlValid)
        #expect(!AgentProfileForm(iconUrl: "https://").iconUrlValid)
    }

    @Test func configureOnlyWhatTheMachineIgnored() {
        let sent = AgentProfileForm(model: "opus", mode: "ask", plan: true)
        #expect(AgentProfileForm.configure(saved: session(["model": "opus", "plan": .bool(true)]), sent: sent, effort: nil).isEmpty)
        #expect(AgentProfileForm.configure(saved: session(), sent: sent, effort: nil)
            == ["mode": "ask", "plan": .bool(true), "model": "opus"])
        #expect(AgentProfileForm.configure(saved: session(["model": "opus", "plan": .bool(true), "effort": "low"]), sent: sent, effort: "high")
            == ["effort": "high"])
        #expect(AgentProfileForm.configure(saved: session(["model": "opus", "plan": .bool(true), "effort": "high"]), sent: sent, effort: "high").isEmpty)
    }

    @Test func paramsCarryTheIdAndRevision() {
        let p = AgentProfileForm(name: "N", job: "J", machine: "h", harness: "codex", mode: "full-access", prompt: "p").params(id: "id", revision: "r")
        #expect(p.id == "id")
        #expect(p.revision == "r")
        #expect(p.harness == .codex)
        #expect(p.mode == .fullAccess)
        #expect(p.model == "")
    }
}
