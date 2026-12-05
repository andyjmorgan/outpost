import Foundation

/// GitHub-flavoured Markdown split into blocks for layout. Inline formatting inside a block is left as
/// Markdown for the view to render. A stand-in for swift-markdown until that dependency is approved.
public enum MarkdownBlock: Equatable, Sendable {
    case heading(level: Int, text: String)
    case paragraph(String)
    case list(ordered: Bool, start: Int, items: [ListItem])
    case quote([MarkdownBlock])
    case code(language: String?, text: String)
    case table(header: [String], alignments: [Alignment], rows: [[String]])
    case rule

    public struct ListItem: Equatable, Sendable {
        public var task: Bool?
        public var blocks: [MarkdownBlock]
    }

    public enum Alignment: Equatable, Sendable { case leading, center, trailing }
}

public enum Markdown {
    public static func blocks(_ text: String) -> [MarkdownBlock] {
        var parser = BlockParser(lines: text.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n"))
        return parser.parse()
    }
}

private struct BlockParser {
    static let maxDepth = 16
    let lines: [String]
    let depth: Int
    var i = 0

    init(lines: [String], depth: Int = 0) {
        self.lines = lines
        self.depth = depth
    }

    /// Quotes and lists nested past the cap stay plain text, so crafted content can't exhaust the stack.
    func nested(_ lines: [String]) -> [MarkdownBlock] {
        guard depth < Self.maxDepth else { return [.paragraph(lines.joined(separator: "\n"))] }
        var inner = BlockParser(lines: lines, depth: depth + 1)
        return inner.parse()
    }

    mutating func parse() -> [MarkdownBlock] {
        var out: [MarkdownBlock] = []
        var paragraph: [String] = []

        func flush() {
            if !paragraph.isEmpty {
                out.append(.paragraph(paragraph.joined(separator: "\n")))
                paragraph = []
            }
        }

        while i < lines.count {
            let line = lines[i]
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if trimmed.isEmpty { flush(); i += 1; continue }

            if let fence = Self.fence(trimmed) {
                flush()
                i += 1
                var code: [String] = []
                while i < lines.count, !lines[i].trimmingCharacters(in: .whitespaces).hasPrefix(fence.marker) {
                    code.append(lines[i]); i += 1
                }
                i += 1
                out.append(.code(language: fence.language, text: code.joined(separator: "\n")))
                continue
            }
            if let (level, text) = Self.heading(trimmed) {
                flush(); out.append(.heading(level: level, text: text)); i += 1; continue
            }
            if Self.isRule(trimmed) {
                flush(); out.append(.rule); i += 1; continue
            }
            if trimmed.hasPrefix(">") {
                flush()
                var quoted: [String] = []
                while i < lines.count, lines[i].trimmingCharacters(in: .whitespaces).hasPrefix(">") {
                    var q = lines[i].trimmingCharacters(in: .whitespaces).dropFirst()
                    if q.first == " " { q = q.dropFirst() }
                    quoted.append(String(q)); i += 1
                }
                out.append(.quote(nested(quoted)))
                continue
            }
            if trimmed.contains("|"), i + 1 < lines.count, let alignments = Self.delimiterRow(lines[i + 1]) {
                flush()
                let header = Self.cells(trimmed)
                i += 2
                var rows: [[String]] = []
                while i < lines.count, lines[i].contains("|"), !lines[i].trimmingCharacters(in: .whitespaces).isEmpty {
                    var row = Self.cells(lines[i])
                    row = Array(row.prefix(header.count)) + Array(repeating: "", count: max(0, header.count - row.count))
                    rows.append(row); i += 1
                }
                out.append(.table(header: header, alignments: alignments, rows: rows))
                continue
            }
            if let marker = Self.listMarker(line) {
                flush()
                out.append(parseList(ordered: marker.ordered, start: marker.number, indent: marker.indent))
                continue
            }
            paragraph.append(trimmed)
            i += 1
        }
        flush()
        return out
    }

    mutating func parseList(ordered: Bool, start: Int, indent: Int) -> MarkdownBlock {
        var items: [MarkdownBlock.ListItem] = []
        while i < lines.count, let marker = Self.listMarker(lines[i]), marker.indent == indent, marker.ordered == ordered {
            var content = [marker.rest]
            i += 1
            while i < lines.count {
                let next = lines[i]
                if next.trimmingCharacters(in: .whitespaces).isEmpty {
                    if i + 1 < lines.count, Self.leadingSpaces(lines[i + 1]) > indent { content.append(""); i += 1; continue }
                    break
                }
                if let m = Self.listMarker(next), m.indent <= indent { break }
                if Self.leadingSpaces(next) <= indent, Self.listMarker(next) == nil, !content.isEmpty,
                   Self.heading(next.trimmingCharacters(in: .whitespaces)) != nil { break }
                content.append(String(next.dropFirst(min(Self.leadingSpaces(next), marker.contentIndent))))
                i += 1
            }
            var task: Bool?
            if let first = content.first {
                if first.hasPrefix("[ ] ") { task = false; content[0] = String(first.dropFirst(4)) }
                else if first.lowercased().hasPrefix("[x] ") { task = true; content[0] = String(first.dropFirst(4)) }
            }
            items.append(.init(task: task, blocks: nested(content)))
        }
        return .list(ordered: ordered, start: start, items: items)
    }

    static func leadingSpaces(_ s: String) -> Int { s.prefix { $0 == " " }.count }

    static func listMarker(_ line: String) -> (ordered: Bool, number: Int, indent: Int, contentIndent: Int, rest: String)? {
        let indent = leadingSpaces(line)
        let body = line.dropFirst(indent)
        if let c = body.first, "-*+".contains(c), body.dropFirst().first == " " {
            return (false, 1, indent, indent + 2, String(body.dropFirst(2)))
        }
        let digits = body.prefix { $0.isNumber }
        if !digits.isEmpty, digits.count <= 9 {
            let after = body.dropFirst(digits.count)
            if let d = after.first, d == "." || d == ")", after.dropFirst().first == " " {
                return (true, Int(digits) ?? 1, indent, indent + digits.count + 2, String(after.dropFirst(2)))
            }
        }
        return nil
    }

    static func fence(_ s: String) -> (marker: String, language: String?)? {
        for marker in ["```", "~~~"] where s.hasPrefix(marker) {
            let info = s.dropFirst(3).trimmingCharacters(in: .whitespaces)
            return (marker, info.isEmpty ? nil : info.split(separator: " ").first.map(String.init))
        }
        return nil
    }

    static func heading(_ s: String) -> (Int, String)? {
        let hashes = s.prefix { $0 == "#" }.count
        guard (1...6).contains(hashes), s.dropFirst(hashes).first == " " else { return nil }
        var text = s.dropFirst(hashes + 1).trimmingCharacters(in: .whitespaces)
        while text.hasSuffix("#") { text = String(text.dropLast()).trimmingCharacters(in: .whitespaces) }
        return (hashes, text)
    }

    static func isRule(_ s: String) -> Bool {
        let compact = s.replacingOccurrences(of: " ", with: "")
        guard compact.count >= 3, let c = compact.first, "-*_".contains(c) else { return false }
        return compact.allSatisfy { $0 == c }
    }

    static func cells(_ line: String) -> [String] {
        var s = line.trimmingCharacters(in: .whitespaces)
        if s.hasPrefix("|") { s.removeFirst() }
        if s.hasSuffix("|") { s.removeLast() }
        return s.split(separator: "|", omittingEmptySubsequences: false).map { $0.trimmingCharacters(in: .whitespaces) }
    }

    static func delimiterRow(_ line: String) -> [MarkdownBlock.Alignment]? {
        guard line.contains("-") else { return nil }
        var result: [MarkdownBlock.Alignment] = []
        for cell in cells(line) {
            let c = cell.trimmingCharacters(in: .whitespaces)
            guard !c.isEmpty, c.allSatisfy({ "-:".contains($0) }), c.contains("-") else { return nil }
            result.append(c.hasPrefix(":") && c.hasSuffix(":") ? .center : c.hasSuffix(":") ? .trailing : .leading)
        }
        return result
    }
}
