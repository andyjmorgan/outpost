import Foundation

/// A key on the terminal's accessory bar.
public enum TerminalKey: Hashable, Sendable {
    case escape, tab, up, down, left, right, home, end, pageUp, pageDown
    case character(Character)

    /// The bar's keys after the two modifiers, in order.
    public static let bar: [TerminalKey] = [
        .up, .down, .left, .right,
        .character("|"), .character("~"), .character("/"), .character("-"), .character("_"), .character(":"),
        .home, .end, .pageUp, .pageDown,
    ]

    public var cap: String {
        switch self {
        case .escape: "esc"
        case .tab: "tab"
        case .up: "↑"
        case .down: "↓"
        case .left: "←"
        case .right: "→"
        case .home: "home"
        case .end: "end"
        case .pageUp: "pgup"
        case .pageDown: "pgdn"
        case .character(let c): String(c)
        }
    }

    public var label: String {
        switch self {
        case .escape: "Escape"
        case .tab: "Tab"
        case .up: "Up"
        case .down: "Down"
        case .left: "Left"
        case .right: "Right"
        case .home: "Home"
        case .end: "End"
        case .pageUp: "Page up"
        case .pageDown: "Page down"
        case .character(let c): String(c)
        }
    }

    public var repeats: Bool { [.up, .down, .left, .right].contains(self) }
}

public struct TerminalModifiers: OptionSet, Hashable, Sendable {
    public let rawValue: Int
    public init(rawValue: Int) { self.rawValue = rawValue }
    public static let control = TerminalModifiers(rawValue: 1)
    public static let alt = TerminalModifiers(rawValue: 2)
}

/// xterm encoding for the bar's keys.
public enum TerminalKeyEncoder {
    public static func encode(_ key: TerminalKey, modifiers: TerminalModifiers = [], applicationCursor: Bool = false) -> [UInt8] {
        let esc: UInt8 = 0x1B
        func csi(_ s: String) -> [UInt8] { [esc, UInt8(ascii: "[")] + Array(s.utf8) }
        func cursor(_ final: Character) -> [UInt8] {
            let code = modifiers.contains(.control) && modifiers.contains(.alt) ? 7
                : modifiers.contains(.control) ? 5 : modifiers.contains(.alt) ? 3 : 0
            if code > 0 { return csi("1;\(code)\(final)") }
            return applicationCursor ? [esc, UInt8(ascii: "O")] + Array(String(final).utf8) : csi(String(final))
        }
        switch key {
        case .escape: return meta([esc])
        case .tab: return meta([0x09])
        case .up: return cursor("A")
        case .down: return cursor("B")
        case .right: return cursor("C")
        case .left: return cursor("D")
        case .home: return cursor("H")
        case .end: return cursor("F")
        case .pageUp: return csi("5~")
        case .pageDown: return csi("6~")
        case .character(let c):
            var bytes = Array(String(c).utf8)
            if modifiers.contains(.control), let control = control(c) { bytes = [control] }
            return meta(bytes)
        }

        func meta(_ bytes: [UInt8]) -> [UInt8] { modifiers.contains(.alt) ? [esc] + bytes : bytes }
    }

    /// The control code for `c`, or nil when Ctrl leaves it as it is.
    public static func control(_ c: Character) -> UInt8? {
        guard let ascii = c.asciiValue else { return nil }
        switch ascii {
        case UInt8(ascii: "a")...UInt8(ascii: "z"): return ascii - UInt8(ascii: "a") + 1
        case UInt8(ascii: "A")...UInt8(ascii: "Z"): return ascii - UInt8(ascii: "A") + 1
        case UInt8(ascii: "@"), UInt8(ascii: " "): return 0x00
        case UInt8(ascii: "["): return 0x1B
        case UInt8(ascii: "\\"): return 0x1C
        case UInt8(ascii: "]"): return 0x1D
        case UInt8(ascii: "^"): return 0x1E
        case UInt8(ascii: "_"): return 0x1F
        case UInt8(ascii: "?"): return 0x7F
        default: return nil
        }
    }
}

/// A sticky modifier cap: a tap arms it for one key, a quick second tap locks it.
public struct StickyModifier: Equatable, Sendable {
    public enum State: Equatable, Sendable { case off, armed, locked }

    public static let doubleTap: TimeInterval = 0.3

    public private(set) var state: State = .off
    private var armedAt: TimeInterval?

    public init() {}

    public var isOn: Bool { state != .off }

    public mutating func tap(at time: TimeInterval) {
        switch state {
        case .off:
            state = .armed
            armedAt = time
        case .armed:
            if let armedAt, time - armedAt <= Self.doubleTap { state = .locked } else { state = .off }
            armedAt = nil
        case .locked:
            state = .off
        }
    }

    /// A key went out with this modifier.
    public mutating func consume() {
        if state == .armed { state = .off }
        armedAt = nil
    }
}

/// OSC 52 lets whatever runs in the shell write the clipboard: only small writes, while the person is in that terminal.
public enum TerminalClipboard {
    public static let maxBytes = 100_000

    public static func accepts(bytes: Int, onScreen: Bool, focused: Bool) -> Bool {
        bytes <= maxBytes && onScreen && focused
    }
}
