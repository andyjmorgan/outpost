import Foundation
import Testing
@testable import OutpostModel

struct MessageTimeTests {
    let calendar = Calendar(identifier: .gregorian)
    let now: Date = {
        var parts = DateComponents()
        parts.calendar = Calendar(identifier: .gregorian)
        parts.year = 2026
        parts.month = 12
        parts.day = 29
        parts.hour = 13
        parts.minute = 21
        return parts.date!
    }()

    func at(_ year: Int, _ month: Int, _ day: Int, _ hour: Int, _ minute: Int) -> Date {
        var parts = DateComponents()
        parts.calendar = calendar
        parts.year = year
        parts.month = month
        parts.day = day
        parts.hour = hour
        parts.minute = minute
        return parts.date!
    }

    @Test func todayIsTimeOnly() {
        let date = at(2026, 12, 29, 9, 4)
        let time = date.formatted(.dateTime.hour(.twoDigits(amPM: .abbreviated)).minute(.twoDigits))
        #expect(MessageTime.short(date, now: now, calendar: calendar) == time)
    }

    @Test func anotherDayAddsTheDate() {
        let date = at(2026, 12, 28, 13, 21)
        let shown = MessageTime.short(date, now: now, calendar: calendar)
        let time = date.formatted(.dateTime.hour(.twoDigits(amPM: .abbreviated)).minute(.twoDigits))
        let day = date.formatted(.dateTime.day().month(.abbreviated))
        #expect(shown == "\(day) \(time)")
    }

    @Test func anotherYearAddsTheYear() {
        let date = at(2025, 12, 28, 13, 21)
        let shown = MessageTime.short(date, now: now, calendar: calendar)
        let time = date.formatted(.dateTime.hour(.twoDigits(amPM: .abbreviated)).minute(.twoDigits))
        let day = date.formatted(.dateTime.day().month(.abbreviated).year())
        #expect(shown == "\(day) \(time)")
    }
}
