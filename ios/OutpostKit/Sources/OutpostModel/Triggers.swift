import Foundation
import OutpostTransport

/// Every named agent's schedule and pending wakes, as its machine reports them. A port of web/src/agents/triggers.ts.
public enum Triggers {
    public struct Schedule: Identifiable, Equatable, Sendable {
        public let row: ActivityRow
        public let state: AgentScheduleState
        public let spec: AgentScheduleSpec
        /// "Daily 09:00 Europe/Dublin", "Every 6 hours".
        public let repeats: String
        public let paused: Bool
        /// None while paused, or when the machine did not say.
        public let next: Date?
        public var id: String { row.id + "/schedule" }
    }

    public struct Wake: Identifiable, Equatable, Sendable {
        public let row: ActivityRow
        public let wakeId: String
        public let at: Date
        /// Empty for the fixed reminder.
        public let message: String
        public let id: String
    }

    public static func repeats(_ spec: AgentScheduleSpec) -> String {
        if spec.kind == "daily" { return "Daily \(spec.time ?? "") \(spec.zone ?? "")" }
        let hours = spec.hours ?? 0
        return hours == 1 ? "Every hour" : "Every \(hours) hours"
    }

    /// Schedules soonest first with paused ones last; wakes soonest first. Ties go by agent name.
    public static func lists(_ sources: [(row: ActivityRow, state: AgentScheduleState)], now: Date = .now)
        -> (schedules: [Schedule], wakes: [Wake]) {
        var schedules: [Schedule] = []
        var wakes: [Wake] = []
        for (row, state) in sources {
            if let spec = state.schedule, spec.kind == "daily" || spec.kind == "interval" {
                let paused = spec.paused == true
                let next: Date? = paused ? nil
                    : state.nextAt.flatMap(Schedules.instant)
                    ?? (spec.kind == "interval" ? Schedules.upcomingRuns(at: spec.at ?? "", hours: spec.hours ?? 0, now: now).first : nil)
                schedules.append(Schedule(row: row, state: state, spec: spec, repeats: repeats(spec), paused: paused, next: next))
            }
            for (i, wake) in Schedules.pendingWakes(state).enumerated() {
                guard let at = Schedules.instant(wake.at) else { continue }
                wakes.append(Wake(row: row, wakeId: wake.id, at: at, message: wake.message ?? "",
                                  id: row.id + "/wake/" + (wake.id.isEmpty ? String(i) : wake.id)))
            }
        }
        let far = Date.distantFuture
        schedules.sort { a, b in
            if a.paused != b.paused { return !a.paused }
            if (a.next ?? far) != (b.next ?? far) { return (a.next ?? far) < (b.next ?? far) }
            return a.row.title.localizedStandardCompare(b.row.title) == .orderedAscending
        }
        wakes.sort { a, b in
            if a.at != b.at { return a.at < b.at }
            if a.row.title != b.row.title { return a.row.title.localizedStandardCompare(b.row.title) == .orderedAscending }
            return a.id < b.id
        }
        return (schedules, wakes)
    }

    /// As a row shows it: "in 25 minutes", "today 14:00", "tomorrow 09:00", "Fri 10:00", "12 Dec 10:00".
    public static func when(_ at: Date, now: Date = .now, calendar: Calendar = .current) -> String {
        let minutes = Int(at.timeIntervalSince(now) / 60)
        if minutes < 1 { return "due now" }
        if minutes < 60 { return "in \(minutes) minute\(minutes == 1 ? "" : "s")" }
        let clock = String(format: "%02d:%02d", calendar.component(.hour, from: at), calendar.component(.minute, from: at))
        if calendar.isDate(at, inSameDayAs: now) { return "today \(clock)" }
        if let tomorrow = calendar.date(byAdding: .day, value: 1, to: now), calendar.isDate(at, inSameDayAs: tomorrow) {
            return "tomorrow \(clock)"
        }
        var english = Calendar(identifier: .gregorian)
        english.timeZone = calendar.timeZone
        english.locale = Locale(identifier: "en_GB")
        if minutes < 6 * 24 * 60 { return "\(english.shortWeekdaySymbols[calendar.component(.weekday, from: at) - 1]) \(clock)" }
        return "\(calendar.component(.day, from: at)) \(english.shortMonthSymbols[calendar.component(.month, from: at) - 1]) \(clock)"
    }
}
