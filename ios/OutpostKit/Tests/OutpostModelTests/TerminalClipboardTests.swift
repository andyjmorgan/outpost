import Testing
@testable import OutpostModel

struct TerminalClipboardTests {
    @Test func onlySmallWritesFromTheFocusedTerminalReachTheClipboard() {
        #expect(TerminalClipboard.accepts(bytes: 12, onScreen: true, focused: true))
        #expect(!TerminalClipboard.accepts(bytes: 100_001, onScreen: true, focused: true))
        #expect(!TerminalClipboard.accepts(bytes: 12, onScreen: false, focused: true))
        #expect(!TerminalClipboard.accepts(bytes: 12, onScreen: true, focused: false))
    }
}
