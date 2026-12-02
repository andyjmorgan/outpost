import Foundation
import Testing
@testable import OutpostModel

struct RelativeTimeTests {
    let now = Date(timeIntervalSince1970: 1_800_000_000)

    func ago(_ seconds: Double) -> Date { now.addingTimeInterval(-seconds) }

    @Test(arguments: [(Double, String, String)]([
        (2.0, "2 seconds ago", "2s"), (45, "45 seconds ago", "45s"), (0, "0 seconds ago", "0s"),
        (60, "1 minute ago", "1m"), (600, "10 minutes ago", "10m"), (3600, "1 hour ago", "1h"),
        (7200, "2 hours ago", "2h"), (86_400, "1 day ago", "1d"), (172_800, "2 days ago", "2d"),
        (2_592_000, "1 month ago", "1mo"), (31_536_000, "1 year ago", "1y"), (11.6 * 2_592_000, "1 year ago", "1y"),
    ]))
    func longAndShort(_ seconds: Double, _ long: String, _ short: String) {
        let stamp = ISO8601DateFormatter().string(from: ago(seconds))
        #expect(RelativeTime.long(ago(seconds), now: now) == long)
        #expect(RelativeTime.short(stamp, now: now) == short)
    }

    @Test func futureAndMissing() {
        #expect(RelativeTime.long(now.addingTimeInterval(5), now: now) == "in 5 seconds")
        #expect(RelativeTime.short(ISO8601DateFormatter().string(from: now.addingTimeInterval(5)), now: now) == "in 5s")
        #expect(RelativeTime.short(nil) == "—")
        #expect(RelativeTime.long("not a date") == "—")
    }
}
