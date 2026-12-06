import Testing
@testable import OutpostModel

struct MarkdownBlocksTests {
    @Test func headingsParagraphsAndRules() {
        #expect(Markdown.blocks("# Title\n\nOne\ntwo\n\n---\nAfter") == [
            .heading(level: 1, text: "Title"), .paragraph("One\ntwo"), .rule, .paragraph("After"),
        ])
    }

    @Test func fencedCodeKeepsItsLines() {
        #expect(Markdown.blocks("```swift\nlet a = 1\n\n  b\n```") == [.code(language: "swift", text: "let a = 1\n\n  b")])
    }

    @Test func listsNestAndCarryTasks() {
        let blocks = Markdown.blocks("- one\n- [x] two\n  - nested\n3. three")
        guard case .list(false, _, let items) = blocks.first else { Issue.record("no list"); return }
        #expect(items.count == 2)
        #expect(items[1].task == true)
        #expect(items[1].blocks.count == 2)
        #expect(blocks.last == .list(ordered: true, start: 3, items: [.init(task: nil, blocks: [.paragraph("three")])]))
    }

    @Test func tablesWithAlignment() {
        #expect(Markdown.blocks("| a | b |\n|:--|--:|\n| 1 | 2 |\n| 3 |") == [
            .table(header: ["a", "b"], alignments: [.leading, .trailing], rows: [["1", "2"], ["3", ""]]),
        ])
    }

    @Test func quotesHoldBlocks() {
        #expect(Markdown.blocks("> **Note**\n> - item") == [
            .quote([.paragraph("**Note**"), .list(ordered: false, start: 1, items: [.init(task: nil, blocks: [.paragraph("item")])])]),
        ])
    }

    @Test func aPipeInProseIsNotATable() {
        #expect(Markdown.blocks("a | b\nnext") == [.paragraph("a | b\nnext")])
    }

    @Test func deepNestingStopsAtSixteenLevelsAsText() {
        func depth(_ blocks: [MarkdownBlock]) -> Int {
            blocks.map { block in
                switch block {
                case .quote(let inner): 1 + depth(inner)
                case .list(_, _, let items): 1 + items.map { depth($0.blocks) }.max()!
                default: 0
                }
            }.max() ?? 0
        }
        let quotes = Markdown.blocks(String(repeating: ">", count: 50_000) + " deep")
        #expect(depth(quotes) == 17)
        let lists = Markdown.blocks(String(repeating: "- ", count: 50_000) + "deep")
        #expect(depth(lists) == 17)
    }
}
