import OutpostModel
import SwiftUI

/// Assistant prose: blocks laid out with the web's collapsing margins, inline Markdown inside each.
struct MarkdownView: View {
    let text: String
    @Environment(\.op) private var c

    var body: some View {
        let blocks = Markdown.blocks(text)
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(blocks.enumerated()), id: \.offset) { index, block in
                BlockView(block: block)
                    .padding(.top, index == 0 ? 0 : Self.gap(blocks[index - 1], block))
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .textSelection(.enabled)
    }

    /// The gap between two blocks is the larger of their margins.
    static func gap(_ a: MarkdownBlock, _ b: MarkdownBlock) -> CGFloat {
        max(margin(a).bottom, margin(b).top)
    }

    static func margin(_ block: MarkdownBlock) -> (top: CGFloat, bottom: CGFloat) {
        switch block {
        case .heading(let level, _): level <= 4 ? (16, 6) : (8, 8)
        case .rule: (16, 16)
        default: (8, 8)
        }
    }
}

private struct BlockView: View {
    let block: MarkdownBlock
    @Environment(\.op) private var c

    var body: some View {
        switch block {
        case .heading(let level, let text):
            InlineText(text: text)
                .opFont(level <= 4 ? .bodyStrong : .prose)
                .font(level == 1 ? .custom(OPFont.Face.sansSemiBold, size: 16, relativeTo: .footnote)
                      : level == 2 ? .custom(OPFont.Face.sansSemiBold, size: 15, relativeTo: .footnote)
                      : level <= 4 ? .custom(OPFont.Face.sansSemiBold, size: 13, relativeTo: .footnote) : nil)
                .foregroundStyle(c.foreground)
                .accessibilityAddTraits(.isHeader)
        case .paragraph(let text):
            InlineText(text: text).opFont(.prose).foregroundStyle(c.foreground)
        case .list(let ordered, let start, let items):
            VStack(alignment: .leading, spacing: 4) {
                ForEach(Array(items.enumerated()), id: \.offset) { index, item in
                    HStack(alignment: .firstTextBaseline, spacing: 0) {
                        Text(ordered ? "\(start + index)." : "•").opFont(.prose).foregroundStyle(c.mutedForeground)
                            .frame(width: 20, alignment: ordered ? .trailing : .leading)
                            .padding(.trailing, 4)
                        if let done = item.task {
                            Image(systemName: done ? "checkmark.square.fill" : "square")
                                .font(.system(size: 12)).foregroundStyle(done ? c.accent : c.borderStrong)
                                .padding(.trailing, 6)
                                .accessibilityLabel(done ? "completed" : "not completed")
                        }
                        VStack(alignment: .leading, spacing: 8) {
                            ForEach(Array(item.blocks.enumerated()), id: \.offset) { _, inner in BlockView(block: inner) }
                        }
                    }
                }
            }
        case .quote(let blocks):
            HStack(spacing: 0) {
                Rectangle().fill(c.borderStrong).frame(width: 2)
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(Array(blocks.enumerated()), id: \.offset) { _, inner in BlockView(block: inner) }
                }
                .padding(.leading, 12)
                .foregroundStyle(c.mutedForeground)
            }
            .fixedSize(horizontal: false, vertical: true)
        case .code(let language, let text):
            if language == "mermaid" || language == "svg" {
                DiagramPlaceholder(language: language ?? "", source: text)
            } else {
                HorizontalOverflow {
                    Text(verbatim: text).opFont(.mono).foregroundStyle(c.codeForeground)
                        .fixedSize(horizontal: true, vertical: true)
                        .padding(.horizontal, 12).padding(.vertical, 10)
                }
                .background(c.code, in: RoundedRectangle(cornerRadius: OPRadius.sm))
                .contextMenu {
                    Button("Copy code", systemImage: "doc.on.doc") { UIPasteboard.general.string = text }
                    ShareLink(item: text)
                }
                .accessibilityLabel("Code")
                .accessibilityValue(text)
            }
        case .table(let header, let alignments, let rows):
            HorizontalOverflow {
                Grid(horizontalSpacing: 0, verticalSpacing: 0) {
                    GridRow { ForEach(Array(header.enumerated()), id: \.offset) { i, cell in tableCell(cell, alignments[safe: i], head: true) } }
                    ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
                        GridRow { ForEach(Array(row.enumerated()), id: \.offset) { i, cell in tableCell(cell, alignments[safe: i], head: false) } }
                    }
                }
                .opBorder(c.border, radius: 0)
            }
            .contextMenu {
                Button("Copy table", systemImage: "tablecells") {
                    UIPasteboard.general.string = ([header] + rows).map { $0.joined(separator: "\t") }.joined(separator: "\n")
                }
            }
            .accessibilityElement(children: .contain)
        case .rule:
            Rectangle().fill(c.border).frame(height: 1)
        }
    }

    private func tableCell(_ text: String, _ alignment: MarkdownBlock.Alignment?, head: Bool) -> some View {
        InlineText(text: text)
            .opFont(.footnote)
            .fontWeight(head ? .semibold : nil)
            .foregroundStyle(c.foreground)
            .multilineTextAlignment(alignment == .trailing ? .trailing : alignment == .center ? .center : .leading)
            .frame(maxWidth: 320, alignment: alignment == .trailing ? .trailing : alignment == .center ? .center : .leading)
            .padding(.vertical, 6).padding(.horizontal, 10)
            .background(head ? c.elevated : .clear)
            .border(c.border, width: 0.5)
    }
}

/// Inline Markdown: strong, emphasis, strikethrough, code and links.
private struct InlineText: View {
    let text: String
    @Environment(\.op) private var c

    var body: some View {
        let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        var attributed = (try? AttributedString(markdown: text, options: options)) ?? AttributedString(text)
        for run in attributed.runs {
            if let intent = run.inlinePresentationIntent, intent.contains(.code) {
                attributed[run.range].font = .custom(OPFont.Face.mono, size: 13 * 0.875, relativeTo: .footnote)
                attributed[run.range].backgroundColor = c.code
            }
            if run.link != nil {
                attributed[run.range].underlineStyle = .single
                attributed[run.range].underlineColor = UIColor(c.accent)
                attributed[run.range].foregroundColor = c.foreground
            }
        }
        return Text(attributed).tint(c.foreground)
    }
}

/// Diagrams are drawn per the Diagrams note in a later slice; until then the source shows as code.
private struct DiagramPlaceholder: View {
    let language: String
    let source: String
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(language == "mermaid" ? "Mermaid diagram" : "SVG image").opFont(.footnote).foregroundStyle(c.mutedForeground)
            CodeBlock(text: source)
        }
    }
}

/// A horizontal scroller only when the content is wider than the page: an idle one still claims drags and stalls the page's scroll.
private struct HorizontalOverflow<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        ViewThatFits(in: .horizontal) {
            content.fixedSize(horizontal: true, vertical: false)
                .frame(maxWidth: .infinity, alignment: .leading)
            ScrollView(.horizontal) { content.fixedSize(horizontal: true, vertical: false) }
                .scrollBounceBehavior(.basedOnSize)
        }
    }
}

extension Array {
    subscript(safe index: Int) -> Element? { indices.contains(index) ? self[index] : nil }
}
