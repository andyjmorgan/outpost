import Foundation
import Observation

/// Pins and flags on sessions, kept on this device only, keyed by machine and session. A port of web/src/session/sessionMarks.ts.
@MainActor @Observable
public final class SessionMarks {
    public struct Mark: Codable, Equatable, Sendable {
        public var pinned = false
        public var flagged = false

        public init(pinned: Bool = false, flagged: Bool = false) {
            self.pinned = pinned
            self.flagged = flagged
        }
    }

    public private(set) var marks: [String: Mark]
    private let defaults: UserDefaults
    private static let key = "outpost.sessionMarks"

    public init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        marks = defaults.data(forKey: Self.key).flatMap { try? JSONDecoder().decode([String: Mark].self, from: $0) } ?? [:]
    }

    public subscript(_ row: ActivityRow) -> Mark { marks[row.id] ?? Mark() }

    public func pinned(_ row: ActivityRow) -> Bool { self[row].pinned }
    public func flagged(_ row: ActivityRow) -> Bool { self[row].flagged }

    /// A session with neither is forgotten.
    public func set(_ row: ActivityRow, pinned: Bool? = nil, flagged: Bool? = nil) {
        var mark = self[row]
        if let pinned { mark.pinned = pinned }
        if let flagged { mark.flagged = flagged }
        if mark.pinned || mark.flagged { marks[row.id] = mark } else { marks[row.id] = nil }
        defaults.set(try? JSONEncoder().encode(marks), forKey: Self.key)
    }

    /// Pinned sessions first, then any whose reminder has gone off, otherwise in the order given.
    /// With `unread`, idle workers with unseen output come after pinned rows and fired reminders.
    public func ranked(_ rows: [ActivityRow], unread: Bool = false) -> [ActivityRow] {
        let rank = { (row: ActivityRow) in
            self.pinned(row) ? 3 : row.session.reminder?.firedAt != nil ? 2 : unread && row.session.unreadWorker ? 1 : 0
        }
        return rows.enumerated().sorted { a, b in
            let ra = rank(a.element), rb = rank(b.element)
            return ra != rb ? ra > rb : a.offset < b.offset
        }.map(\.element)
    }
}

/// Reminders about a session: the machine keeps them and the server times them. The agent is not woken.
public enum Reminders {
    public static func inAnHour(_ now: Date, calendar: Calendar = .current) -> Date {
        let hour = now.addingTimeInterval(3600)
        return calendar.dateInterval(of: .minute, for: hour)?.start ?? hour
    }

    public static func tomorrowMorning(_ now: Date, calendar: Calendar = .current) -> Date {
        let tomorrow = calendar.date(byAdding: .day, value: 1, to: now) ?? now
        return calendar.date(bySettingHour: 9, minute: 0, second: 0, of: tomorrow) ?? tomorrow
    }

    /// As briefly as reads clearly: "15:40", "Tomorrow 9:00", "Wed 16 Dec 9:00".
    public static func label(_ at: Date, now: Date, calendar: Calendar = .current) -> String {
        let time = at.formatted(.dateTime.hour().minute())
        if calendar.isDate(at, inSameDayAs: now) { return time }
        if let tomorrow = calendar.date(byAdding: .day, value: 1, to: now), calendar.isDate(at, inSameDayAs: tomorrow) {
            return "Tomorrow \(time)"
        }
        let sameYear = calendar.component(.year, from: at) == calendar.component(.year, from: now)
        let day = sameYear ? at.formatted(.dateTime.weekday(.abbreviated).day().month(.abbreviated))
            : at.formatted(.dateTime.weekday(.abbreviated).day().month(.abbreviated).year())
        return "\(day) \(time)"
    }
}
