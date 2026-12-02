import Foundation
import OutpostTransport

/// A named agent's saved assignment. A port of web/src/agents/schedule.ts.
public enum AgentSchedule: Equatable, Sendable {
    case once(at: String, task: String? = nil)
    case daily(time: String, zone: String, task: String? = nil)
    case interval(at: String, hours: Int, task: String? = nil)

    public init?(_ spec: AgentScheduleSpec?) {
        guard let spec else { return nil }
        switch spec.kind {
        case "once": self = .once(at: spec.at ?? "", task: spec.task)
        case "daily": self = .daily(time: spec.time ?? "", zone: spec.zone ?? "", task: spec.task)
        case "interval": self = .interval(at: spec.at ?? "", hours: spec.hours ?? 0, task: spec.task)
        default: return nil
        }
    }

    public var spec: AgentScheduleSpec {
        switch self {
        case .once(let at, let task): AgentScheduleSpec(kind: "once", at: at, task: task)
        case .daily(let time, let zone, let task): AgentScheduleSpec(kind: "daily", time: time, zone: zone, task: task)
        case .interval(let at, let hours, let task): AgentScheduleSpec(kind: "interval", at: at, hours: hours, task: task)
        }
    }

    public var kind: ScheduleKind {
        switch self {
        case .once: .once
        case .daily: .daily
        case .interval: .interval
        }
    }

    public var task: String? {
        switch self {
        case .once(_, let task), .daily(_, _, let task), .interval(_, _, let task): task
        }
    }

    /// The first run of a once or interval schedule.
    var at: String? {
        switch self {
        case .once(let at, _), .interval(let at, _, _): at
        case .daily: nil
        }
    }
}

public enum ScheduleKind: String, CaseIterable, Sendable {
    case off, once, daily, interval

    public var label: String {
        switch self {
        case .off: "Off"
        case .once: "Once"
        case .daily: "Every day"
        case .interval: "Every X hours"
        }
    }
}

/// What the editor holds: every kind's fields at once, so switching kind keeps what was typed.
public struct ScheduleDraft: Equatable, Sendable {
    public var kind: ScheduleKind
    /// yyyy-MM-dd in the device's zone.
    public var date: String
    public var firstTime: String
    public var hours: String
    public var time: String
    public var zone: String
    public var task: String

    public init(saved: AgentSchedule?, now: Date = .now, timeZone: TimeZone = .current) {
        let first = saved?.at.flatMap(Schedules.instant) ?? now.addingTimeInterval(10 * 60)
        let stamp = Schedules.localStamp(first, timeZone)
        kind = saved?.kind ?? .off
        date = String(stamp.prefix(10))
        firstTime = String(stamp.suffix(5))
        if case .interval(_, let hours, _) = saved { self.hours = String(hours) } else { hours = "6" }
        if case .daily(let time, let zone, _) = saved {
            self.time = time
            self.zone = zone
        } else {
            time = "09:00"
            zone = timeZone.identifier
        }
        task = saved?.task ?? ""
    }
}

/// What a save should send: nothing, a cancellation, or a schedule.
public enum ScheduleChange: Equatable, Sendable {
    case unchanged, cancel, set(AgentSchedule)
}

public struct ScheduleProblem: Error, Equatable, Sendable, CustomStringConvertible {
    public let message: String
    public var description: String { message }

    static let time = ScheduleProblem(message: "Enter a time such as 14:30 or 2pm.")
    static let missing = ScheduleProblem(message: "Choose a time that exists on this date in your time zone.")
    static let hours = ScheduleProblem(message: "Enter a positive whole number of hours within the supported date range.")
    static let past = ScheduleProblem(message: "Choose a first run in the future.")
}

public enum Schedules {
    static let hour: Int64 = 3_600_000
    /// Date.UTC(9999, 11, 31, 23, 59, 59, 999): the last instant the RFC 3339 wire can carry.
    static let lastMillis: Int64 = 253_402_300_799_999

    /// Clock times with or without a colon, and an optional am/pm suffix, as HH:MM.
    public static func clockTime(_ input: String) -> String? {
        let pattern = /(\d{1,2})(?::?(\d{2}))?\s*(am|pm)?/.ignoresCase().asciiOnlyDigits()
        guard let match = input.trimmingCharacters(in: .whitespacesAndNewlines).wholeMatch(of: pattern),
              var hour = Int(match.1) else { return nil }
        let minutes = match.2.map(String.init) ?? "00"
        let suffix = match.3?.lowercased()
        if Int(minutes)! > 59 || (suffix != nil ? hour < 1 || hour > 12 : hour > 23) { return nil }
        if let suffix { hour = hour % 12 + (suffix == "pm" ? 12 : 0) }
        return (hour < 10 ? "0" : "") + String(hour) + ":" + minutes
    }

    /// An untouched definition stays under its original scheduling grant.
    public static func change(_ draft: ScheduleDraft, saved: AgentSchedule?, now: Date = .now,
                              timeZone: TimeZone = .current) throws(ScheduleProblem) -> ScheduleChange {
        if draft.kind == .off { return saved == nil ? .unchanged : .cancel }
        guard let time = clockTime(draft.kind == .daily ? draft.time : draft.firstTime) else { throw .time }
        let sameTask = draft.task == (saved?.task ?? "")
        if draft.kind == .daily {
            if case .daily(let savedTime, let savedZone, _) = saved, sameTask, time == savedTime, draft.zone == savedZone {
                return .unchanged
            }
            return .set(.daily(time: time, zone: draft.zone, task: draft.task))
        }

        // Keep the original seconds and offset, including the second occurrence of a repeated local time.
        let stamp = draft.date + "T" + time
        let savedAt = saved?.at
        let original = savedAt.flatMap { at in instant(at).map { localStamp($0, timeZone) } == stamp ? at : nil }
        guard let at = original.map(instant) ?? localDate(stamp, timeZone), localStamp(at, timeZone) == stamp else {
            throw .missing
        }
        let hours = Int(draft.hours)
        if draft.kind == .interval {
            guard draft.hours.wholeMatch(of: /[0-9]+/) != nil, let hours, hours >= 1,
                  Double(millis(at)) + Double(hours) * Double(hour) <= Double(lastMillis) else { throw .hours }
        }
        if sameTask, original != nil {
            if draft.kind == .once, case .once = saved { return .unchanged }
            if draft.kind == .interval, case .interval(_, let savedHours, _) = saved, hours == savedHours { return .unchanged }
        }
        var keepAnchor = false
        if original != nil, case .interval = saved, draft.kind == .interval { keepAnchor = true }
        if at <= now, !keepAnchor { throw .past }
        let instant = original ?? isoString(at)
        return draft.kind == .interval
            ? .set(.interval(at: instant, hours: hours ?? 0, task: draft.task))
            : .set(.once(at: instant, task: draft.task))
    }

    /// The next three runs of an interval, keeping the first run's phase after downtime.
    public static func upcomingRuns(at: String, hours: Int, now: Date) -> [Date] {
        guard let start = instant(at), hours > 0 else { return [] }
        let anchor = millis(start), period = Int64(hours) * hour, current = millis(now)
        let first = anchor > current ? anchor : anchor + ((current - anchor) / period + 1) * period
        return [first, first + period, first + 2 * period].filter { $0 <= lastMillis }
            .map { Date(timeIntervalSince1970: Double($0) / 1000) }
    }

    // MARK: Instants

    /// An RFC 3339 instant, to the millisecond as a browser keeps it.
    public static func instant(_ text: String) -> Date? {
        let pattern = /(\d{4})-(\d{2})-(\d{2})[Tt](\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?([Zz]|[+-]\d{2}:\d{2})/.asciiOnlyDigits()
        guard let m = text.wholeMatch(of: pattern) else { return nil }
        var parts = DateComponents()
        parts.year = Int(m.1); parts.month = Int(m.2); parts.day = Int(m.3)
        parts.hour = Int(m.4); parts.minute = Int(m.5); parts.second = Int(m.6)
        guard let base = gregorian(.gmt).date(from: parts) else { return nil }
        let fraction = m.7.map { String($0.prefix(3)).padding(toLength: 3, withPad: "0", startingAt: 0) } ?? "000"
        var offset = 0
        if m.8 != "Z", m.8 != "z" {
            let sign = m.8.first == "-" ? -1 : 1
            offset = sign * (Int(m.8.dropFirst().prefix(2))! * 3600 + Int(m.8.suffix(2))! * 60)
        }
        let ms = Int64(base.timeIntervalSince1970) * 1000 - Int64(offset) * 1000 + Int64(fraction)!
        return Date(timeIntervalSince1970: Double(ms) / 1000)
    }

    /// toISOString(): UTC with milliseconds.
    public static func isoString(_ date: Date) -> String {
        let ms = millis(date)
        let whole = Date(timeIntervalSince1970: Double(ms.floorDiv(1000)))
        let p = gregorian(.gmt).dateComponents([.year, .month, .day, .hour, .minute, .second], from: whole)
        return String(format: "%04d-%02d-%02dT%02d:%02d:%02d.%03dZ", p.year!, p.month!, p.day!, p.hour!, p.minute!, p.second!,
                      Int(ms - ms.floorDiv(1000) * 1000))
    }

    /// yyyy-MM-ddTHH:mm in the zone.
    public static func localStamp(_ date: Date, _ zone: TimeZone) -> String {
        let p = gregorian(zone).dateComponents([.year, .month, .day, .hour, .minute], from: date)
        return String(format: "%04d-%02d-%02dT%02d:%02d", p.year!, p.month!, p.day!, p.hour!, p.minute!)
    }

    /// A yyyy-MM-ddTHH:mm wall time in the zone; a time skipped by a clock change comes back moved, as in a browser.
    static func localDate(_ stamp: String, _ zone: TimeZone) -> Date? {
        guard let m = stamp.wholeMatch(of: /(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.asciiOnlyDigits()) else { return nil }
        var parts = DateComponents()
        parts.year = Int(m.1); parts.month = Int(m.2); parts.day = Int(m.3); parts.hour = Int(m.4); parts.minute = Int(m.5)
        return gregorian(zone).date(from: parts)
    }

    static func millis(_ date: Date) -> Int64 { Int64((date.timeIntervalSince1970 * 1000).rounded()) }

    static func gregorian(_ zone: TimeZone) -> Calendar {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = zone
        return calendar
    }
}

private extension Int64 {
    func floorDiv(_ d: Int64) -> Int64 { self >= 0 ? self / d : -((-self + d - 1) / d) }
}
