import Testing
@testable import OutpostModel

struct TerminalKeysTests {
    private func hex(_ bytes: [UInt8]) -> String { bytes.map { String(format: "%02X", $0) }.joined(separator: " ") }

    @Test func plainKeys() {
        #expect(TerminalKeyEncoder.encode(.escape) == [0x1B])
        #expect(TerminalKeyEncoder.encode(.tab) == [0x09])
        #expect(TerminalKeyEncoder.encode(.character("|")) == [0x7C])
        #expect(TerminalKeyEncoder.encode(.pageUp) == Array("\u{1B}[5~".utf8))
        #expect(TerminalKeyEncoder.encode(.pageDown) == Array("\u{1B}[6~".utf8))
    }

    @Test func arrowsFollowApplicationCursorMode() {
        #expect(TerminalKeyEncoder.encode(.up) == Array("\u{1B}[A".utf8))
        #expect(TerminalKeyEncoder.encode(.up, applicationCursor: true) == Array("\u{1B}OA".utf8))
        #expect(TerminalKeyEncoder.encode(.left) == Array("\u{1B}[D".utf8))
        #expect(TerminalKeyEncoder.encode(.right, applicationCursor: true) == Array("\u{1B}OC".utf8))
        #expect(TerminalKeyEncoder.encode(.home) == Array("\u{1B}[H".utf8))
        #expect(TerminalKeyEncoder.encode(.end, applicationCursor: true) == Array("\u{1B}OF".utf8))
    }

    @Test func modifiedArrows() {
        #expect(TerminalKeyEncoder.encode(.up, modifiers: .control) == Array("\u{1B}[1;5A".utf8))
        #expect(TerminalKeyEncoder.encode(.down, modifiers: .alt, applicationCursor: true) == Array("\u{1B}[1;3B".utf8))
        #expect(TerminalKeyEncoder.encode(.left, modifiers: [.control, .alt]) == Array("\u{1B}[1;7D".utf8))
    }

    @Test func controlCharacters() {
        #expect(TerminalKeyEncoder.encode(.character("c"), modifiers: .control) == [0x03])
        #expect(TerminalKeyEncoder.encode(.character("B"), modifiers: .control) == [0x02])
        #expect(TerminalKeyEncoder.encode(.character("_"), modifiers: .control) == [0x1F])
        #expect(TerminalKeyEncoder.encode(.character("~"), modifiers: .control) == [0x7E])
        #expect(TerminalKeyEncoder.control("?") == 0x7F)
        #expect(TerminalKeyEncoder.control(" ") == 0x00)
        #expect(TerminalKeyEncoder.control("[") == 0x1B)
        #expect(TerminalKeyEncoder.control("1") == nil)
    }

    @Test func altPrefixesEscape() {
        #expect(hex(TerminalKeyEncoder.encode(.character("b"), modifiers: .alt)) == "1B 62")
        #expect(hex(TerminalKeyEncoder.encode(.character("c"), modifiers: [.control, .alt])) == "1B 03")
        #expect(hex(TerminalKeyEncoder.encode(.escape, modifiers: .alt)) == "1B 1B")
    }

    @Test func stickyTapArmsForOneKey() {
        var m = StickyModifier()
        m.tap(at: 0)
        #expect(m.state == .armed)
        m.consume()
        #expect(m.state == .off)
    }

    @Test func stickyDoubleTapLocks() {
        var m = StickyModifier()
        m.tap(at: 0)
        m.tap(at: 0.25)
        #expect(m.state == .locked)
        m.consume()
        #expect(m.state == .locked)
        m.tap(at: 5)
        #expect(m.state == .off)
    }

    @Test func stickySlowSecondTapDisarms() {
        var m = StickyModifier()
        m.tap(at: 0)
        m.tap(at: 0.5)
        #expect(m.state == .off)
    }
}
