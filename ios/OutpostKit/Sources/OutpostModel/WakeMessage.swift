import Foundation

/// A host wake notice followed by its plain-text reminder.
public struct WakeMessage: Equatable, Sendable {
    public var body: String

    /// Remove only the known wake envelope, preserving the reminder exactly as sent.
    public static func parse(_ text: String) -> WakeMessage? {
        let raw = text.drop(while: { $0.isWhitespace })
        // Swift treats CRLF as one Character. Slice with the same prefix we matched so the
        // reminder starts at a Character boundary for either host line ending.
        for newline in ["\n", "\r\n"] {
            let notice = ["<outpost-notification>", "This is a wake up call issued by outpost", "</outpost-notification>"].joined(separator: newline)
            if raw == notice { return WakeMessage(body: "") }
            let prefix = notice + newline + newline
            if raw.hasPrefix(prefix) {
                return WakeMessage(body: String(raw.dropFirst(prefix.count)))
            }
        }
        return nil
    }
}
