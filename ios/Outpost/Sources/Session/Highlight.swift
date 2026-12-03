import SwiftUI

/// Colours code by token for the common languages. A light tokenizer rather than a grammar engine:
/// keywords, strings, numbers, comments and types, which is what reading a reply on a phone needs.
enum Highlight {
    enum Token { case plain, keyword, string, number, comment, type, tag, attribute, added, removed, meta }

    private final class Box { let value: AttributedString; init(_ v: AttributedString) { value = v } }
    nonisolated(unsafe) private static let cache = NSCache<NSString, Box>()

    static func attributed(_ text: String, language: String?, colors c: OutpostColors) -> AttributedString {
        let lang = language.map(normalise) ?? ""
        guard let grammar = Grammar.of(lang), text.count <= 40_000 else { return AttributedString(text) }
        let key = "\(lang)\n\(c.plum.description)\(c.success.description)\n\(text)" as NSString
        if let hit = cache.object(forKey: key) { return hit.value }
        var out = AttributedString()
        for (piece, token) in grammar.tokens(text) {
            var run = AttributedString(piece)
            if let color = color(token, c) { run.foregroundColor = color }
            out += run
        }
        cache.setObject(Box(out), forKey: key)
        return out
    }

    static func label(_ language: String) -> String { normalise(language) }

    private static func normalise(_ language: String) -> String {
        let l = language.lowercased()
        return ["js": "javascript", "ts": "typescript", "py": "python", "sh": "bash", "shell": "bash", "zsh": "bash",
                "console": "bash", "yml": "yaml", "rb": "ruby", "rs": "rust", "golang": "go", "c++": "cpp",
                "cs": "csharp", "c#": "csharp", "kt": "kotlin", "objc": "objective-c", "patch": "diff",
                "htm": "html", "md": "markdown", "jsonc": "json", "tf": "hcl", "dockerfile": "docker"][l] ?? l
    }

    private static func color(_ token: Token, _ c: OutpostColors) -> Color? {
        switch token {
        case .plain: nil
        case .keyword: c.plum
        case .string: c.success
        case .number: c.warning
        case .comment: c.faintForeground
        case .type: c.info
        case .tag: c.info
        case .attribute: c.plum
        case .added: c.success
        case .removed: c.danger
        case .meta: c.mutedForeground
        }
    }
}

private struct Grammar {
    enum Shape { case code, markup, diff, json }
    var shape: Shape = .code
    var keywords: Set<String> = []
    var line: [String] = []
    var block: (String, String)?
    var quotes: Set<Character> = ["\"", "'"]
    var capitalisedTypes = true
    var dollarVariables = false

    static func of(_ lang: String) -> Grammar? {
        let cLike: [String] = ["//"]
        switch lang {
        case "swift":
            return Grammar(keywords: words("""
                actor any as associatedtype async await break case catch class continue default defer deinit do else enum extension
                fallthrough false fileprivate final for func guard if import in init inout internal is lazy let mutating nil
                nonisolated open operator override private protocol public repeat rethrows return self Self some static struct
                subscript super switch throw throws true try typealias var weak where while
                """), line: cLike, block: ("/*", "*/"), quotes: ["\""])
        case "go":
            return Grammar(keywords: words("""
                break case chan const continue default defer else fallthrough for func go goto if import interface map package
                range return select struct switch type var true false nil iota any error string int int64 int32 uint byte rune
                bool float64 float32 make new len cap append panic recover
                """), line: cLike, block: ("/*", "*/"), quotes: ["\"", "'", "`"], capitalisedTypes: false)
        case "javascript", "typescript", "tsx", "jsx", "mjs", "cjs":
            return Grammar(keywords: words("""
                abstract as async await break case catch class const constructor continue debugger declare default delete do else
                enum export extends false finally for from function get if implements import in instanceof interface keyof let
                namespace new null of private protected public readonly return satisfies set static super switch this throw true
                try type typeof undefined var void while yield
                """), line: cLike, block: ("/*", "*/"), quotes: ["\"", "'", "`"])
        case "java", "kotlin", "csharp", "c", "cpp", "objective-c", "dart", "scala", "php", "rust", "zig":
            return Grammar(keywords: words("""
                abstract as async await auto bool boolean break byte case catch char class const constexpr continue crate default
                defer delete do double dyn else enum explicit extends extern false final finally float fn for fun if impl
                implements import in inline int interface internal is let long loop match mod move mut namespace new null
                nullptr object operator override package private protected pub public readonly ref return sealed self short
                signed sizeof static struct super switch template this throw throws trait true try typedef typename unsafe
                unsigned use using val var virtual void volatile when where while
                """), line: cLike, block: ("/*", "*/"), quotes: ["\"", "'"])
        case "python":
            return Grammar(keywords: words("""
                and as assert async await break class continue def del elif else except False finally for from global if import
                in is lambda None nonlocal not or pass raise return self True try while with yield match case print
                """), line: ["#"], quotes: ["\"", "'"])
        case "ruby":
            return Grammar(keywords: words("""
                alias and begin break case class def defined do else elsif end ensure false for if in module next nil not or redo
                rescue retry return self super then true undef unless until when while yield require attr_reader attr_accessor
                """), line: ["#"], quotes: ["\"", "'"])
        case "bash", "fish", "powershell", "docker", "makefile", "make":
            return Grammar(keywords: words("""
                if then else elif fi for while until do done case esac in function return local export readonly set unset source
                echo exit cd FROM RUN CMD COPY ADD ENV ARG WORKDIR ENTRYPOINT EXPOSE USER LABEL VOLUME
                """), line: ["#"], quotes: ["\"", "'"], capitalisedTypes: false, dollarVariables: true)
        case "yaml", "toml", "ini", "conf", "hcl", "properties", "env", "dotenv", "r", "perl", "elixir", "nix":
            return Grammar(keywords: words("true false null yes no on off nil"), line: ["#"], quotes: ["\"", "'"], capitalisedTypes: false)
        case "sql", "postgres", "postgresql", "mysql", "sqlite":
            return Grammar(keywords: Set(words("""
                select from where and or not insert into values update set delete create table index view drop alter add column
                primary key foreign references join left right inner outer full on as group by order having limit offset union
                all distinct case when then else end null is in like between exists returning with default constraint unique
                begin commit rollback transaction int integer text varchar boolean timestamp serial bigint
                """).flatMap { [$0, $0.uppercased()] }), line: ["--"], block: ("/*", "*/"), quotes: ["'", "\""], capitalisedTypes: false)
        case "lua", "haskell", "elm":
            return Grammar(keywords: words("""
                and break do else elseif end false for function if in local nil not or repeat return then true until while
                case class data deriving import instance let module newtype of type where
                """), line: ["--"], quotes: ["\"", "'"])
        case "css", "scss", "less":
            return Grammar(keywords: words("important inherit initial none auto"), line: lang == "css" ? [] : ["//"],
                           block: ("/*", "*/"), quotes: ["\"", "'"], capitalisedTypes: false)
        case "html", "xml", "svg", "vue", "plist", "xhtml":
            return Grammar(shape: .markup)
        case "diff":
            return Grammar(shape: .diff)
        case "json", "json5", "geojson":
            return Grammar(shape: .json, keywords: ["true", "false", "null"])
        default:
            return nil
        }
    }

    private static func words(_ s: String) -> Set<String> {
        Set(s.split(whereSeparator: { $0 == " " || $0 == "\n" }).map(String.init))
    }

    func tokens(_ text: String) -> [(String, Highlight.Token)] {
        switch shape {
        case .diff: diffTokens(text)
        case .markup: markupTokens(Array(text))
        case .json, .code: codeTokens(Array(text))
        }
    }

    private func diffTokens(_ text: String) -> [(String, Highlight.Token)] {
        text.split(separator: "\n", omittingEmptySubsequences: false).enumerated().map { index, line in
            let token: Highlight.Token = line.hasPrefix("+++") || line.hasPrefix("---") || line.hasPrefix("@@") || line.hasPrefix("diff ")
                ? .meta : line.hasPrefix("+") ? .added : line.hasPrefix("-") ? .removed : .plain
            return ((index == 0 ? "" : "\n") + line, token)
        }
    }

    private func codeTokens(_ s: [Character]) -> [(String, Highlight.Token)] {
        var out: [(String, Highlight.Token)] = []
        var plain = ""
        var i = 0
        func flush() { if !plain.isEmpty { out.append((plain, .plain)); plain = "" } }
        func starts(_ p: String, at j: Int) -> Bool {
            let chars = Array(p)
            guard j + chars.count <= s.count else { return false }
            return Array(s[j..<j + chars.count]) == chars
        }
        func take(_ end: Int, _ token: Highlight.Token) {
            flush(); out.append((String(s[i..<end]), token)); i = end
        }
        while i < s.count {
            let ch = s[i]
            if let marker = line.first(where: { starts($0, at: i) }), marker != "#" || i == 0 || s[i - 1].isWhitespace {
                var j = i
                while j < s.count, s[j] != "\n" { j += 1 }
                take(j, .comment); continue
            }
            if let (open, close) = block, starts(open, at: i) {
                var j = i + open.count
                while j < s.count, !starts(close, at: j) { j += 1 }
                take(min(s.count, j + close.count), .comment); continue
            }
            if quotes.contains(ch) {
                var j = i + 1
                while j < s.count, s[j] != ch {
                    if s[j] == "\\" { j += 1 } else if s[j] == "\n", ch != "`" { break }
                    j += 1
                }
                let end = min(s.count, j + 1)
                if shape == .json {
                    var k = end
                    while k < s.count, s[k] == " " { k += 1 }
                    take(end, k < s.count && s[k] == ":" ? .type : .string)
                } else {
                    take(end, .string)
                }
                continue
            }
            if dollarVariables, ch == "$", i + 1 < s.count, s[i + 1].isLetter || s[i + 1] == "{" || s[i + 1] == "_" {
                var j = i + 1
                if s[j] == "{" { while j < s.count, s[j] != "}" { j += 1 }; j += 1 }
                else { while j < s.count, s[j].isLetter || s[j].isNumber || s[j] == "_" { j += 1 } }
                take(min(j, s.count), .attribute); continue
            }
            if ch.isNumber, i == 0 || !(s[i - 1].isLetter || s[i - 1] == "_") {
                var j = i
                while j < s.count, s[j].isHexDigit || s[j] == "." || s[j] == "_" || s[j] == "x" || s[j] == "X" { j += 1 }
                take(j, .number); continue
            }
            if ch.isLetter || ch == "_" || ch == "@" {
                var j = i + 1
                while j < s.count, s[j].isLetter || s[j].isNumber || s[j] == "_" { j += 1 }
                let word = String(s[i..<j])
                if keywords.contains(word) { take(j, .keyword) }
                else if ch == "@" { take(j, .attribute) }
                else if capitalisedTypes, ch.isUppercase, word.count > 1 { take(j, .type) }
                else { plain += word; i = j }
                continue
            }
            plain.append(ch); i += 1
        }
        flush()
        return out
    }

    private func markupTokens(_ s: [Character]) -> [(String, Highlight.Token)] {
        var out: [(String, Highlight.Token)] = []
        var plain = ""
        var i = 0
        func flush() { if !plain.isEmpty { out.append((plain, .plain)); plain = "" } }
        while i < s.count {
            if s[i] == "<", i + 3 < s.count, s[i + 1] == "!", s[i + 2] == "-", s[i + 3] == "-" {
                flush()
                var j = i + 4
                while j + 2 < s.count, !(s[j] == "-" && s[j + 1] == "-" && s[j + 2] == ">") { j += 1 }
                let end = min(s.count, j + 3)
                out.append((String(s[i..<end]), .comment)); i = end; continue
            }
            if s[i] == "<" {
                flush()
                var j = i + 1
                if j < s.count, s[j] == "/" || s[j] == "?" || s[j] == "!" { j += 1 }
                while j < s.count, !s[j].isWhitespace, s[j] != ">", s[j] != "/" { j += 1 }
                out.append((String(s[i..<j]), .tag)); i = j
                while i < s.count, s[i] != ">" {
                    if s[i] == "\"" || s[i] == "'" {
                        let q = s[i]; var k = i + 1
                        while k < s.count, s[k] != q { k += 1 }
                        let end = min(s.count, k + 1)
                        flush(); out.append((String(s[i..<end]), .string)); i = end
                    } else if s[i].isLetter {
                        var k = i
                        while k < s.count, s[k].isLetter || s[k].isNumber || s[k] == "-" || s[k] == ":" || s[k] == "_" { k += 1 }
                        flush(); out.append((String(s[i..<k]), .attribute)); i = k
                    } else {
                        plain.append(s[i]); i += 1
                    }
                }
                flush()
                if i < s.count { out.append((">", .tag)); i += 1 }
                continue
            }
            plain.append(s[i]); i += 1
        }
        flush()
        return out
    }
}
