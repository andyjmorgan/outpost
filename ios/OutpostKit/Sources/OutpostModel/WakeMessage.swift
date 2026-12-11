import Foundation

/// A host wake notice followed by its plain-text reminder.
public struct WakeMessage: Equatable, Sendable {
    public var body: String

    /// Remove only the known wake envelope, preserving the reminder exactly as sent.
    public static func parse(_ text: String) -> WakeMessage? {
        let notice = #"^\s*<outpost-notification>\r?\nThis is a wake up call issued by outpost\r?\n</outpost-notification>(?:\r?\n\r?\n|$)"#
        guard let range = text.range(of: notice, options: .regularExpression) else { return nil }
        return WakeMessage(body: String(text[range.upperBound...]))
    }
}
