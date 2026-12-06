import Foundation

/// What an approval shows comes from the agent: nothing in it may hide what is being approved.
public enum ApprovalText {
    static let hidden: Set<UInt32> = [
        0x061C, 0x180E, 0x200B, 0x200C, 0x200D, 0x200E, 0x200F, 0x2060, 0xFEFF,
        0x202A, 0x202B, 0x202C, 0x202D, 0x202E, 0x2066, 0x2067, 0x2068, 0x2069,
    ]

    /// Bidi and zero-width controls drawn as their code points, and long runs of blank lines as one marker line.
    public static func visible(_ text: String) -> String {
        var out = ""
        for scalar in text.unicodeScalars {
            if hidden.contains(scalar.value) {
                out += String(format: "⟨U+%04X⟩", scalar.value)
            } else {
                out.unicodeScalars.append(scalar)
            }
        }
        var lines: [Substring] = []
        var blanks = 0
        func flush() {
            if blanks > 2 { lines.append("⋯ \(blanks) blank lines ⋯") } else { lines += Array(repeating: "", count: blanks) }
            blanks = 0
        }
        for line in out.split(separator: "\n", omittingEmptySubsequences: false) {
            if line.allSatisfy(\.isWhitespace) { blanks += 1; continue }
            flush()
            lines.append(line)
        }
        flush()
        return lines.joined(separator: "\n")
    }
}

/// Whether a scrolled region of an approval still hides some of its text.
public struct ReadState: Equatable, Sendable {
    public var content: Double?
    public var container: Double?
    public var reached = false

    public init() {}

    public var unread: Bool {
        guard let content, let container else { return false }
        return content > container + 1 && !reached
    }
}
