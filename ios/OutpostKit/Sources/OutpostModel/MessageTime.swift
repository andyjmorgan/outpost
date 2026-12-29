import Foundation

/// The clock under a conversation message: the time today, and the date as well on any other day.
public enum MessageTime {
    public static func short(_ date: Date, now: Date = Date(), calendar: Calendar = .current) -> String {
        let time = date.formatted(.dateTime.hour(.twoDigits(amPM: .abbreviated)).minute(.twoDigits))
        if calendar.isDate(date, inSameDayAs: now) { return time }
        let sameYear = calendar.component(.year, from: date) == calendar.component(.year, from: now)
        let day = sameYear
            ? date.formatted(.dateTime.day().month(.abbreviated))
            : date.formatted(.dateTime.day().month(.abbreviated).year())
        return "\(day) \(time)"
    }
}
