import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostWire

struct TriggersTests {
    let now = Schedules.instant("2026-12-09T10:00:00Z")!
    var utc: Calendar {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = .gmt
        return calendar
    }

    func agent(_ name: String) -> ActivityRow {
        ActivityRow(hostId: "h", machine: "studio", stale: false, session: session(name, status: "idle", updated: "2026-12-01T00:00:00Z"),
                    title: name, folder: "")
    }

    @Test func schedulesRunSoonestFirstWithPausedOnesLastAndWakesSoonestFirst() {
        let daily = AgentScheduleState(schedule: AgentScheduleSpec(kind: "daily", time: "09:00", zone: "Europe/Dublin"),
                                       nextAt: "2026-12-10T09:00:00Z", revision: "r",
                                       wakes: [AgentWake(id: "w2", at: "2026-12-09T12:00:00Z", message: "Check CI")])
        let hourly = AgentScheduleState(schedule: AgentScheduleSpec(kind: "interval", at: "2026-12-09T09:30:00Z", hours: 1),
                                        revision: "r", wakes: [AgentWake(id: "w1", at: "2026-12-09T11:00:00Z")])
        let paused = AgentScheduleState(schedule: AgentScheduleSpec(kind: "interval", at: "2026-12-01T00:00:00Z", hours: 6, paused: true),
                                        nextAt: "2026-12-09T12:00:00Z", revision: "r", wakes: [])
        let lists = Triggers.lists([(agent("Paused"), paused), (agent("Daily"), daily), (agent("Hourly"), hourly)], now: now)
        #expect(lists.schedules.map(\.row.title) == ["Hourly", "Daily", "Paused"])
        #expect(lists.schedules.map(\.repeats) == ["Every hour", "Daily 09:00 Europe/Dublin", "Every 6 hours"])
        #expect(lists.schedules[0].next == Schedules.instant("2026-12-09T10:30:00Z"))
        #expect(lists.schedules[2].next == nil)
        #expect(lists.wakes.map(\.wakeId) == ["w1", "w2"])
        #expect(lists.wakes.map(\.message) == ["", "Check CI"])
    }

    @Test(arguments: [
        ("2026-12-09T10:00:20Z", "due now"), ("2026-12-09T10:25:00Z", "in 25 minutes"), ("2026-12-09T14:00:00Z", "today 14:00"),
        ("2026-12-10T09:00:00Z", "tomorrow 09:00"), ("2026-12-11T10:00:00Z", "Fri 10:00"), ("2026-12-25T10:00:00Z", "25 Dec 10:00"),
    ])
    func whenReadsAsARowShowsIt(_ at: String, _ expected: String) {
        #expect(Triggers.when(Schedules.instant(at)!, now: now, calendar: utc) == expected)
    }

    @Test func remindersComeOnTheMinuteOrAtNineTomorrow() {
        let at = Schedules.instant("2026-12-09T10:17:42Z")!
        #expect(Reminders.inAnHour(at, calendar: utc) == Schedules.instant("2026-12-09T11:17:00Z"))
        #expect(Reminders.tomorrowMorning(at, calendar: utc) == Schedules.instant("2026-12-10T09:00:00Z"))
    }
}
