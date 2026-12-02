import Foundation

/// The web's relative times: date-fns formatDistanceToNowStrict with a suffix, and its short form.
public enum RelativeTime {
    /// "45 seconds ago", "1 minute ago", "in 5 seconds"; "—" when missing.
    public static func long(_ timestamp: String?, now: Date = Date()) -> String {
        guard let timestamp, let date = Timestamp.parse(timestamp) else { return "—" }
        return long(date, now: now)
    }

    public static func long(_ date: Date, now: Date = Date()) -> String {
        let ms = abs(now.timeIntervalSince(date)) * 1000
        let minutes = ms / 60_000
        let (n, unit): (Int, String)
        if minutes < 1 {
            (n, unit) = (Int((ms / 1000).rounded()), "second")
        } else if minutes < 60 {
            (n, unit) = (Int(minutes.rounded()), "minute")
        } else if minutes < 1440 {
            (n, unit) = (Int((minutes / 60).rounded()), "hour")
        } else if minutes < 43_200 {
            (n, unit) = (Int((minutes / 1440).rounded()), "day")
        } else if minutes < 525_600 {
            let months = Int((minutes / 43_200).rounded())
            (n, unit) = months == 12 ? (1, "year") : (months, "month")
        } else {
            (n, unit) = (Int((minutes / 525_600).rounded()), "year")
        }
        let phrase = "\(n) \(unit)\(n == 1 ? "" : "s")"
        return date > now ? "in \(phrase)" : "\(phrase) ago"
    }

    /// "45s", "1m", "2h", "1mo"; "in 5s" for the future; "—" when missing.
    public static func short(_ timestamp: String?, now: Date = Date()) -> String {
        var s = long(timestamp, now: now)
        if let r = s.range(of: " ago") { s.removeSubrange(r) }
        for (pattern, replacement) in [(" seconds?", "s"), (" minutes?", "m"), (" hours?", "h"), (" days?", "d"),
                                       (" months?", "mo"), (" years?", "y")] {
            if let r = s.range(of: pattern, options: .regularExpression) {
                s.replaceSubrange(r, with: replacement)
                break
            }
        }
        return s
    }
}
