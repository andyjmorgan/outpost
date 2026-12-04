import OutpostModel
import SwiftUI

/// Assistant prose: blocks laid out with the web's collapsing margins, inline Markdown inside each.
struct MarkdownView: View {
    let text: String
    var streaming = false
    @Environment(\.op) private var c

    var body: some View {
        let blocks = Markdown.blocks(text)
        // While a reply is still being written its last fence may be half there; a diagram waits for its close.
        let fences = streaming ? text.split(separator: "\n", omittingEmptySubsequences: false)
            .filter { let t = $0.drop { $0 == " " || $0 == "\t" }; return t.hasPrefix("```") || t.hasPrefix("~~~") }.count : 0
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(blocks.enumerated()), id: \.offset) { index, block in
                BlockView(block: block, unfinished: fences % 2 == 1 && index == blocks.count - 1)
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
    var unfinished = false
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
            let parts = ReplyImages.split(text)
            if parts.count == 1, case .text(let only) = parts[0] {
                InlineText(text: only).opFont(.prose).foregroundStyle(c.foreground)
            } else {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(Array(parts.enumerated()), id: \.offset) { _, part in
                        switch part {
                        case .text(let t): InlineText(text: t).opFont(.prose).foregroundStyle(c.foreground)
                        case .image(let alt, let src):
                            if ReplyImages.isRemote(src) {
                                InlineText(text: "[\(alt.isEmpty ? src : alt)](\(src))").opFont(.prose).foregroundStyle(c.foreground)
                            } else {
                                MachineImage(path: src, label: alt, wide: true)
                            }
                        }
                    }
                }
            }
        case .list(let ordered, let start, let items):
            VStack(alignment: .leading, spacing: 4) {
                ForEach(Array(items.enumerated()), id: \.offset) { index, item in
                    HStack(alignment: .firstTextBaseline, spacing: 0) {
                        if ordered || item.task == nil {
                            Text(ordered ? "\(start + index)." : "•").opFont(.prose).foregroundStyle(c.mutedForeground)
                                .frame(width: 20, alignment: ordered ? .trailing : .leading)
                                .padding(.trailing, 4)
                        }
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
            let lang = language?.lowercased()
            if unfinished, lang == "mermaid" || lang == "svg" {
                DrawingPending(label: "Drawing…")
            } else if lang == "mermaid" {
                DiagramView(kind: .mermaid, source: text)
            } else if lang == "svg", text.range(of: #"<svg[\s>][\s\S]*</svg>"#, options: [.regularExpression, .caseInsensitive]) != nil {
                DiagramView(kind: .svg, source: text)
            } else {
                FencedCode(language: language, text: text)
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
        CappedWidth(max: 320) {
            InlineText(text: text)
                .opFont(.footnote)
                .fontWeight(head ? .semibold : nil)
                .foregroundStyle(c.foreground)
                .multilineTextAlignment(alignment == .trailing ? .trailing : alignment == .center ? .center : .leading)
        }
        .frame(maxWidth: .infinity, alignment: alignment == .trailing ? .trailing : alignment == .center ? .center : .leading)
        .padding(.vertical, 6).padding(.horizontal, 10)
        .frame(maxHeight: .infinity, alignment: .top)
        .background(head ? c.elevated : .clear)
        .border(c.border, width: 0.5)
    }
}

/// Inline Markdown: strong, emphasis, strikethrough, code and links.
private struct InlineText: View {
    let text: String
    @Environment(\.op) private var c
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    /// Plex italic isn't bundled, so emphasis slants the upright face, as a browser synthesises it.
    static func slanted(strong: Bool, size: DynamicTypeSize) -> Font {
        let base = (strong ? OPFont.bodyStrong : OPFont.prose)
            .uiFont(for: UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(size)))
        let descriptor = base.fontDescriptor.withMatrix(CGAffineTransform(a: 1, b: 0, c: 0.2, d: 1, tx: 0, ty: 0))
        return Font(UIFont(descriptor: descriptor, size: OPFont.prose.uiFont(for: UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(size))).pointSize))
    }

    var body: some View {
        let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        var attributed = (try? AttributedString(markdown: text, options: options)) ?? AttributedString(text)
        for run in attributed.runs {
            if let intent = run.inlinePresentationIntent, intent.contains(.code) {
                attributed[run.range].font = .custom(OPFont.Face.mono, size: 13 * 0.875, relativeTo: .footnote)
                attributed[run.range].backgroundColor = c.code
            }
            if let intent = run.inlinePresentationIntent, intent.contains(.emphasized) {
                attributed[run.range].font = Self.slanted(strong: intent.contains(.stronglyEmphasized), size: dynamicTypeSize)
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

/// A fenced block: its language and a copy button above, the code coloured by token.
private struct FencedCode: View {
    let language: String?
    let text: String
    @Environment(\.op) private var c
    @State private var copied = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                Text(language.map(Highlight.label) ?? "").opFont(.monoMicro).foregroundStyle(c.faintForeground)
                Spacer(minLength: 0)
                Button {
                    UIPasteboard.general.string = text
                    copied = true
                    Task { try? await Task.sleep(for: .seconds(1.5)); copied = false }
                } label: {
                    Image(systemName: copied ? "checkmark" : "doc.on.doc")
                        .font(.system(size: 11)).foregroundStyle(copied ? c.success : c.mutedForeground)
                        .frame(width: 24, height: 20)
                        .contentShape(Rectangle().inset(by: -10))
                }
                .buttonStyle(.plain)
                .accessibilityLabel(copied ? "Copied" : "Copy code")
            }
            .padding(.leading, 12).padding(.trailing, 6).padding(.top, 4)
            HorizontalOverflow {
                Text(Highlight.attributed(text, language: language, colors: c)).opFont(.mono).foregroundStyle(c.codeForeground)
                    .fixedSize(horizontal: true, vertical: true)
                    .padding(.horizontal, 12).padding(.top, 2).padding(.bottom, 10)
            }
        }
        .background(c.code, in: RoundedRectangle(cornerRadius: OPRadius.sm))
        .contextMenu {
            Button("Copy code", systemImage: "doc.on.doc") { UIPasteboard.general.string = text }
            ShareLink(item: text)
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(language.map { "\(Highlight.label($0)) code" } ?? "Code")
    }
}

/// Images written into a paragraph as Markdown, pulled out to be drawn as images.
enum ReplyImages {
    enum Part { case text(String), image(alt: String, src: String) }

    nonisolated(unsafe) private static let pattern = /!\[([^\]]*)\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)/

    static func split(_ text: String) -> [Part] {
        guard text.contains("![") else { return [.text(text)] }
        var parts: [Part] = []
        var rest = text[...]
        while let match = rest.firstMatch(of: pattern) {
            let before = rest[..<match.range.lowerBound].trimmingCharacters(in: .whitespacesAndNewlines)
            if !before.isEmpty { parts.append(.text(before)) }
            parts.append(.image(alt: String(match.1), src: String(match.2)))
            rest = rest[match.range.upperBound...]
        }
        let tail = rest.trimmingCharacters(in: .whitespacesAndNewlines)
        if !tail.isEmpty { parts.append(.text(tail)) }
        return parts.isEmpty ? [.text(text)] : parts
    }

    /// The app takes images from nowhere but the machine; an address on the web stays a link.
    static func isRemote(_ src: String) -> Bool {
        src.range(of: #"^(https?:)?//"#, options: [.regularExpression, .caseInsensitive]) != nil || src.hasPrefix("data:")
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

/// Its ideal width up to `max`, and the height it needs at that width, so wrapped text never spills out.
private struct CappedWidth: Layout {
    let max: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let view = subviews.first else { return .zero }
        let width = min(view.sizeThatFits(.unspecified).width, max, proposal.width ?? .infinity)
        return CGSize(width: width, height: view.sizeThatFits(ProposedViewSize(width: width, height: nil)).height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, proposal: ProposedViewSize(width: bounds.width, height: nil))
    }
}

extension Array {
    subscript(safe index: Int) -> Element? { indices.contains(index) ? self[index] : nil }
}
