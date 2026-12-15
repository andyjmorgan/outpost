import Foundation
import OutpostWire
import XCTest
@testable import Outpost

final class HeadroomTests: XCTestCase {
    private let hour = 3600
    private let day = 24 * 3600
    private let fiveHours = 5 * 3600
    private let sevenDays = 7 * 24 * 3600
    private let now = ISO8601DateFormatter().date(from: "2026-12-15T12:00:00Z")!

    private func after(_ seconds: Int) -> String {
        ISO8601DateFormatter().string(from: now.addingTimeInterval(TimeInterval(seconds)))
    }

    private func limit(_ id: String, _ used: Double, resetsIn seconds: Int? = nil, window: Int? = nil) -> CatalogLimit {
        CatalogLimit(id: id, label: id, usedPercent: used, resetsAt: seconds.map(after), windowSeconds: window)
    }

    private func usage(_ limits: [CatalogLimit]) -> UsageReadResult {
        UsageReadResult(limits: limits, fetchedAt: "2026-12-15T12:00:00Z")
    }

    private func pick(_ candidates: [(NewSessionModel.Harness, UsageReadResult?)]) -> NewSessionModel.Harness? {
        candidates.min { NewSessionModel.betterHeadroom(($0.1, $0.0), ($1.1, $1.0), now: now) }?.0
    }

    func testExpiringCapacityBeatsLowerUsedWeeklyPlans() {
        let claude = usage([
            limit("five_hour", 0, resetsIn: fiveHours, window: fiveHours),
            limit("seven_day", 25, resetsIn: 5 * day, window: sevenDays),
        ])
        let codex = usage([
            limit("primary", 0, resetsIn: fiveHours, window: fiveHours),
            limit("secondary", 5, resetsIn: 6 * day, window: sevenDays),
        ])
        let grok = usage([
            limit("weekly", 60, resetsIn: 6 * hour, window: sevenDays),
        ])
        XCTAssertEqual(pick([(.claude, claude), (.codex, codex), (.grok, grok)]), .grok)
    }

    func testReserveBlocksNearlyExhaustedResettingWindows() {
        let claude = usage([limit("seven_day", 40, resetsIn: 5 * day, window: sevenDays)])
        for used in [90.0, 95.0] {
            let grok = usage([limit("weekly", used, resetsIn: hour, window: sevenDays)])
            XCTAssertEqual(pick([(.claude, claude), (.grok, grok)]), .claude)
        }
        // When all subscriptions are below the 10% reserve, raw remaining breaks the tie.
        let tightClaude = usage([limit("seven_day", 92, resetsIn: 5 * day, window: sevenDays)])
        let tighterGrok = usage([limit("weekly", 96, resetsIn: hour, window: sevenDays)])
        XCTAssertEqual(pick([(.claude, tightClaude), (.grok, tighterGrok)]), .claude)
    }

    func testShortWindowThrottlesOnlyWhenBehindPaceOrBelowReserve() {
        // Untouched 5h window does not cap weekly surplus.
        let claudeSurplus = usage([
            limit("five_hour", 0, resetsIn: fiveHours, window: fiveHours),
            limit("seven_day", 10, resetsIn: day, window: sevenDays),
        ])
        let grok = usage([limit("weekly", 60, resetsIn: 12 * hour, window: sevenDays)])
        XCTAssertEqual(pick([(.claude, claudeSurplus), (.grok, grok)]), .claude)

        // Hot 5h window throttles Claude behind Codex.
        let claudeHot = usage([
            limit("five_hour", 85, resetsIn: 4 * hour, window: fiveHours),
            limit("seven_day", 10, resetsIn: day, window: sevenDays),
        ])
        let codex = usage([
            limit("primary", 10, resetsIn: 4 * hour, window: fiveHours),
            limit("secondary", 30, resetsIn: 5 * day, window: sevenDays),
        ])
        XCTAssertEqual(pick([(.claude, claudeHot), (.codex, codex)]), .codex)
    }

    func testUsageLineShowsTightestWindowResetTime() {
        let grok = usage([limit("weekly", 60, resetsIn: 6 * hour, window: sevenDays)])
        XCTAssertEqual(NewSessionModel.usageLine(for: grok, harness: .grok, now: now), "40% left · resets in 6h")

        let claude = usage([
            limit("five_hour", 10, resetsIn: 3 * hour, window: fiveHours),
            limit("seven_day", 25, resetsIn: 5 * day, window: sevenDays),
            limit("seven_day_fable", 95, resetsIn: 5 * day, window: sevenDays),
        ])
        XCTAssertEqual(NewSessionModel.usageLine(for: claude, harness: .claude, now: now), "75% left · resets in 5d · Fable 5%")

        // Missing or past reset time omits the reset clause.
        let noReset = usage([limit("five_hour", 42, resetsIn: -hour, window: fiveHours)])
        XCTAssertEqual(NewSessionModel.usageLine(for: noReset, harness: .claude, now: now), "58% left")
    }
}
