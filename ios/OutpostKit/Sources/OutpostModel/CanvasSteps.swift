import Foundation
import OutpostWire

/// What a step looks like, after the web's toolIcons: the key names the picture, so steps that look alike count together.
/// A tool server's icon, and its own for a dark theme when it has one.
public struct ServerIcon: Hashable, Sendable {
    public let light: String
    public let dark: String?

    public init(light: String, dark: String? = nil) {
        self.light = light
        self.dark = dark
    }

    public func uri(dark wanted: Bool) -> String { wanted ? dark ?? light : light }
}

public enum ToolIcons {
    private static let programs: [(Set<String>, String)] = [
        (["uv", "uvx", "pytest", "poetry"], "python"),
        (["claude"], "claude"),
        (["codex"], "codex"),
        (["git"], "git"),
        (["gh"], "github"),
        (["grep", "egrep", "fgrep", "rg", "ag", "sed", "awk"], "text-search"),
        (["cat", "head", "tail", "less", "more", "bat", "wc", "nl"], "read"),
        (["ls", "find", "fd", "tree", "du"], "find"),
        (["npm", "npx", "node", "pnpm", "yarn", "bun", "bunx"], "package"),
        (["docker", "kubectl", "helm", "podman"], "container"),
        (["curl", "wget"], "globe"),
        (["sleep", "until", "while", "wait", "watch"], "wait"),
        (["go"], "go"),
    ]

    private static let builtin = ["Read": "read", "NotebookRead": "read", "Grep": "text-search", "Glob": "find", "LS": "find",
                                  "WebFetch": "globe",
                                  // Grok's, by the label it gives each or its own name.
                                  "Search": "text-search", "List Files": "find", "read_file": "read", "grep": "text-search", "glob": "find"]
    private static let wrappers: Set<String> = ["sudo", "env", "time", "nohup", "nice", "exec", "command"]
    private static let setup: Set<String> = ["cd", "pushd", "export", "set", "source", ".", "unset"]

    /// The program a shell command runs: past `cd x &&`, variables, `sudo` and the like, and a path.
    public static func program(_ command: String) -> String {
        let parts = command.replacingOccurrences(of: "&&", with: "\n").replacingOccurrences(of: "||", with: "\n")
            .split(omittingEmptySubsequences: false) { $0 == ";" || $0 == "|" || $0 == "\n" }
        for part in parts {
            let words = part.split(whereSeparator: \.isWhitespace).map(String.init)
            var n = 0
            while n < words.count {
                let w = words[n]
                if isAssignment(w) || wrappers.contains(w) {
                    n += 1
                } else if w == "timeout" {
                    n += (n + 1 < words.count && words[n + 1].first?.isNumber == true) ? 2 : 1
                } else {
                    break
                }
            }
            guard n < words.count, !setup.contains(words[n]) else { continue }
            var word = Substring(words[n])
            if let f = word.first, f == "\"" || f == "'" { word = word.dropFirst() }
            if let l = word.last, l == "\"" || l == "'" { word = word.dropLast() }
            return word.split(separator: "/", omittingEmptySubsequences: false).last.map(String.init) ?? ""
        }
        return ""
    }

    private static func isAssignment(_ w: String) -> Bool {
        guard let eq = w.firstIndex(of: "="), eq != w.startIndex else { return false }
        let name = w[..<eq]
        guard let first = name.first, first.isASCII, first.isLetter || first == "_" else { return false }
        return name.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "_") }
    }

    private static func isPython(_ p: String) -> Bool {
        if p.range(of: #"^python\d*(\.\d+)?$"#, options: .regularExpression) != nil { return true }
        return p.range(of: #"^pip\d*$"#, options: .regularExpression) != nil
    }

    public static func commandKey(_ command: String) -> String {
        let p = program(command)
        if isPython(p) { return "python" }
        return programs.first { $0.0.contains(p) }?.1 ?? "terminal"
    }

    /// Each tool server's icon in one conversation, from any step that carried it; later steps win.
    public static func serverIcons(_ items: [SessionItem]) -> [String: ServerIcon] {
        var icons: [String: ServerIcon] = [:]
        for item in items where item.type == "tool" {
            if let server = item.body["server"]?.stringValue, let icon = carried(item) { icons[server] = icon }
        }
        return icons
    }

    /// A tool server's own picture as data URIs: the step's own, else one its server's other steps carried.
    public static func picture(_ item: SessionItem, serverIcons: [String: ServerIcon] = [:]) -> ServerIcon? {
        guard item.type == "tool" else { return nil }
        return carried(item) ?? item.body["server"]?.stringValue.flatMap { serverIcons[$0] }
    }

    private static func carried(_ item: SessionItem) -> ServerIcon? {
        func image(_ key: String) -> String? { item.body[key]?.stringValue.flatMap { $0.hasPrefix("data:image/") ? $0 : nil } }
        return image("icon").map { ServerIcon(light: $0, dark: image("iconDark")) }
    }

    /// The picture's key for a step that uses a tool, or nil for one that does not.
    public static func key(_ item: SessionItem, serverIcons: [String: ServerIcon] = [:]) -> String? {
        switch item.type {
        case "command": return commandKey(item.body["command"]?.stringValue ?? "")
        case "file_change": return "file_change"
        case "web_search": return "globe"
        case "tool":
            if let icon = picture(item, serverIcons: serverIcons) { return "mcp:" + (item.body["server"]?.stringValue ?? icon.light) }
            return builtin[item.body["name"]?.stringValue ?? ""] ?? "tool"
        default: return nil
        }
    }
}

public struct RankedTool: Sendable, Hashable {
    public var key: String
    public var count: Int
    public var item: SessionItem
}

/// The tools a run used most, most used first; a tie goes to the one used first.
public func rankTools(_ items: [SessionItem], limit: Int = 3, keyOf: (SessionItem) -> String?) -> [RankedTool] {
    var seen: [String: Int] = [:]
    var out: [(tool: RankedTool, first: Int)] = []
    for (n, item) in items.enumerated() {
        guard let key = keyOf(item) else { continue }
        let i: Int
        if let found = seen[key] {
            i = found
        } else {
            i = out.count
            seen[key] = i
            out.append((RankedTool(key: key, count: 0, item: item), n))
        }
        out[i].tool.count += 1
        out[i].tool.item = item
    }
    return out.sorted { $0.tool.count != $1.tool.count ? $0.tool.count > $1.tool.count : $0.first < $1.first }
        .prefix(limit).map(\.tool)
}

/// Terminal output as text: escape sequences removed and carriage returns applied, colours dropped.
public enum TerminalText {
    public static func clean(_ text: String) -> String {
        guard text.unicodeScalars.contains(where: { $0 == "\u{1B}" || $0 == "\r" || $0 == "\u{9B}" }) else { return text }
        var lines: [[Unicode.Scalar]] = [[]]
        var cursor = 0
        let s = Array(text.unicodeScalars)
        var i = 0
        func put(_ c: Unicode.Scalar) {
            if cursor < lines[lines.count - 1].count { lines[lines.count - 1][cursor] = c } else { lines[lines.count - 1].append(c) }
            cursor += 1
        }
        while i < s.count {
            let c = s[i]
            switch c {
            case "\u{1B}":
                i += 1
                guard i < s.count else { break }
                switch s[i] {
                case "[":
                    i += 1
                    while i < s.count, !(0x40...0x7E).contains(s[i].value) { i += 1 }
                    i += 1
                case "]":
                    i += 1
                    while i < s.count, s[i] != "\u{07}", !(s[i] == "\u{1B}" && i + 1 < s.count && s[i + 1] == "\\") { i += 1 }
                    i += i < s.count && s[i] == "\u{1B}" ? 2 : 1
                case "(", ")", "*", "+":
                    i += 2
                default:
                    i += 1
                }
                continue
            case "\u{9B}":
                i += 1
                while i < s.count, !(0x40...0x7E).contains(s[i].value) { i += 1 }
                i += 1
                continue
            case "\r":
                if i + 1 < s.count, s[i + 1] == "\n" { break }
                cursor = 0
            case "\n":
                lines.append([])
                cursor = 0
            default:
                put(c)
            }
            i += 1
        }
        return lines.map { String(String.UnicodeScalarView($0)) }.joined(separator: "\n")
    }
}

public enum StepText {
    /// The newest step's one-line gist: a command as typed, a tool and its target, a search query.
    public static func latest(_ items: [SessionItem]) -> String? {
        for item in items.reversed() {
            let line: String = switch item.type {
            case "command": firstLine(item.body["command"]?.stringValue ?? "")
            case "tool":
                [toolLabel(name: item.body["name"]?.stringValue ?? "", server: item.body["server"]?.stringValue),
                 firstLine(toolHint(item.body["input"]))].filter { !$0.isEmpty }.joined(separator: " ")
            case "web_search": firstLine(item.body["query"]?.stringValue ?? "")
            default: ""
            }
            if !line.isEmpty { return line }
        }
        return nil
    }

    public static func firstLine(_ s: String) -> String {
        let trimmed = s.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.split(separator: "\n", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? ""
    }

    /// Under a command's output: a non-zero exit code and whether the output was cut, or nil when neither.
    public static func exitLine(exitCode: Int?, truncated: Bool) -> String? {
        var parts: [String] = []
        if let exitCode, exitCode != 0 { parts.append("Exit code \(exitCode)") }
        if truncated { parts.append("Only the end of the output is kept.") }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    /// Token counts as the compaction divider writes them: 812, 27.4k, 167k.
    public static func tokens(_ n: Double) -> String {
        if n >= 1000 { return String(format: n >= 100_000 ? "%.0fk" : "%.1fk", n / 1000) }
        if let i = Int(exactly: n) { return String(i) }
        return String(n)
    }

    public static func compactionSizes(before: JSONValue?, after: JSONValue?) -> String? {
        guard case .number(let b)? = before, case .number(let a)? = after, b > 0, a > 0 else { return nil }
        return "· \(tokens(b)) → \(tokens(a)) tokens"
    }

    /// The model_switch divider's words: the model refused a turn and the agent retried it on
    /// another. Names when the host gave them, else ids; a local scope is a background task's.
    public static func modelSwitch(_ body: JSONValue) -> String {
        func text(_ key: String) -> String? {
            if case .string(let s)? = body[key], !s.isEmpty { return s }
            return nil
        }
        let from = text("fromName") ?? text("from")
        let to = text("toName") ?? text("to") ?? "another model"
        let who = text("scope") == "local" ? "A background task switched" : "Switched"
        return "\(who)\(from.map { " from " + $0 } ?? "") to \(to) after a flagged message"
    }

    /// MCP tools arrive as mcp__<server>__<tool> and read as "server · tool".
    public static func toolLabel(name: String, server: String?) -> String {
        guard let server, !server.isEmpty else { return name }
        let short = name.components(separatedBy: "__").dropFirst(2).joined(separator: "__")
        return "\(server) · \(short.isEmpty ? name : short)"
    }

    /// A tool row's summary: the first of the input's telling fields, if it is text.
    public static func toolHint(_ input: JSONValue?) -> String {
        guard case .object(let o)? = input else { return "" }
        for key in ["file_path", "path", "pattern", "url", "query", "description"] {
            if let value = o[key], value != .null { return value.stringValue ?? "" }
        }
        return ""
    }

    /// The text a value shows as: a string as it is, nothing for null, anything else pretty JSON.
    public static func shown(_ value: JSONValue?) -> String {
        switch value {
        case nil, .null?: ""
        case .string(let s)?: s
        case let v?: PrettyJSON.print(v)
        }
    }

    public static func unknownWhat(where place: String, count: JSONValue?) -> String {
        guard case .number(let n)? = count, n > 1 else { return place }
        return "\(place), \(Int(n)) times"
    }
}

/// JSON written as JSON.stringify(v, null, 2) does, keys sorted since the wire value keeps no order.
public enum PrettyJSON {
    public static func print(_ value: JSONValue, indent: Int = 0) -> String {
        let pad = String(repeating: "  ", count: indent + 1)
        let close = String(repeating: "  ", count: indent)
        switch value {
        case .null: return "null"
        case .bool(let b): return b ? "true" : "false"
        case .number(let n): return number(n)
        case .string(let s): return quote(s)
        case .array(let a):
            if a.isEmpty { return "[]" }
            return "[\n" + a.map { pad + print($0, indent: indent + 1) }.joined(separator: ",\n") + "\n" + close + "]"
        case .object(let o):
            if o.isEmpty { return "{}" }
            return "{\n" + o.keys.sorted().map { pad + quote($0) + ": " + print(o[$0]!, indent: indent + 1) }
                .joined(separator: ",\n") + "\n" + close + "}"
        }
    }

    static func number(_ n: Double) -> String {
        if n.isFinite, n == n.rounded(), abs(n) < 1e15 { return String(Int64(n)) }
        return n.isFinite ? String(n) : "null"
    }

    static func quote(_ s: String) -> String {
        var out = "\""
        for c in s.unicodeScalars {
            switch c {
            case "\"": out += "\\\""
            case "\\": out += "\\\\"
            case "\n": out += "\\n"
            case "\r": out += "\\r"
            case "\t": out += "\\t"
            case "\u{08}": out += "\\b"
            case "\u{0C}": out += "\\f"
            default:
                if c.value < 0x20 { out += String(format: "\\u%04x", c.value) } else { out.unicodeScalars.append(c) }
            }
        }
        return out + "\""
    }

    /// JSON text re-indented with its keys in the order they arrived; nil when it is not JSON.
    public static func reindent(_ text: String) -> String? {
        guard let data = text.data(using: .utf8),
              (try? JSONSerialization.jsonObject(with: data, options: .fragmentsAllowed)) != nil else { return nil }
        let s = Array(text.unicodeScalars)
        var out = String.UnicodeScalarView()
        var depth = 0
        var i = 0
        func newline() {
            out.append("\n")
            for _ in 0..<(depth * 2) { out.append(" ") }
        }
        func nextSignificant(_ from: Int) -> Unicode.Scalar? {
            var j = from
            while j < s.count, [" ", "\n", "\r", "\t"].contains(s[j]) { j += 1 }
            return j < s.count ? s[j] : nil
        }
        while i < s.count {
            let c = s[i]
            switch c {
            case "\"":
                out.append(c)
                i += 1
                while i < s.count, s[i] != "\"" {
                    if s[i] == "\\", i + 1 < s.count { out.append(s[i]); i += 1 }
                    out.append(s[i])
                    i += 1
                }
                if i < s.count { out.append(s[i]) }
            case "{", "[":
                let closer: Unicode.Scalar = c == "{" ? "}" : "]"
                out.append(c)
                if nextSignificant(i + 1) == closer {
                    var j = i + 1
                    while s[j] != closer { j += 1 }
                    out.append(closer)
                    i = j
                } else {
                    depth += 1
                    newline()
                }
            case "}", "]":
                depth -= 1
                newline()
                out.append(c)
            case ",":
                out.append(c)
                newline()
            case ":":
                out.append(":")
                out.append(" ")
            case " ", "\n", "\r", "\t":
                break
            default:
                out.append(c)
            }
            i += 1
        }
        return String(out)
    }
}

/// The agent's to-do list.
public struct PlanStep: Hashable, Sendable {
    public enum State: Sendable { case done, inProgress, toDo }
    public var text: String
    public var state: State

    public static func steps(_ body: JSONValue) -> [PlanStep] {
        guard case .array(let steps)? = body["steps"] else { return [] }
        return steps.map { step in
            let state: State = switch step["status"]?.stringValue {
            case "completed": .done
            case "in_progress": .inProgress
            default: .toDo
            }
            return PlanStep(text: step["text"]?.stringValue ?? "", state: state)
        }
    }

    public static func summary(_ steps: [PlanStep]) -> String {
        "\(steps.filter { $0.state == .done }.count) of \(steps.count) done"
    }
}

/// An objective the agent works toward across turns (Grok's /goal): the goal item and its goal_end divider, as
/// web/src/session/controls.tsx reads them.
public enum GoalStep {
    /// The goal's own state as a dot and a word. The word is the agent's: its status, or while the goal is active
    /// the phase of the work. Every kind of pause reads "Paused". The item's status is its turn's, not the goal's.
    public static func state(_ body: JSONValue) -> (tone: StatusTone, label: String) {
        let status = body["status"]?.stringValue ?? ""
        let phase = body["phase"]?.stringValue ?? ""
        switch status {
        case "active":
            if body["verifying"] == .bool(true) || phase.hasPrefix("verif") { return (.accent, "Verifying") }
            return (.accent, phase.isEmpty || phase == "idle" ? "Active" : worded(phase))
        case "complete": return (.success, "Complete")
        case "blocked": return (.danger, "Blocked")
        case "budget_limited": return (.warning, "Budget limited")
        default:
            if status.hasSuffix("paused") { return (.muted, "Paused") }
            let word = worded(status)
            return (.muted, word.isEmpty ? "Unknown" : word)
        }
    }

    /// One of the agent's own words as a label: budget_limited is "Budget limited".
    public static func worded(_ word: String) -> String {
        let w = word.replacingOccurrences(of: "_", with: " ").trimmingCharacters(in: .whitespaces)
        return w.prefix(1).uppercased() + w.dropFirst()
    }

    public struct Row: Hashable, Sendable {
        public var label: String
        public var value: String
        public var mono: Bool
    }

    /// What the opened step lists: the objective in full, then only what the agent has counted.
    public static func rows(_ body: JSONValue) -> [Row] {
        func n(_ v: JSONValue?) -> Double { if case .number(let d)? = v, d > 0 { d } else { 0 } }
        var rows = [Row(label: "Objective", value: body["objective"]?.stringValue ?? "", mono: false)]
        let total = n(body["deliverables"]?["total"])
        if total > 0 { rows.append(Row(label: "Deliverables", value: "\(Int(n(body["deliverables"]?["done"]))) of \(Int(total)) done", mono: false)) }
        let worked = n(body["rounds"]?["worked"]), verified = n(body["rounds"]?["verified"])
        if worked > 0 || verified > 0 { rows.append(Row(label: "Rounds", value: "\(Int(worked)) worked, \(Int(verified)) verified", mono: false)) }
        if n(body["continuations"]) > 0 { rows.append(Row(label: "Continuations", value: String(Int(n(body["continuations"]))), mono: true)) }
        if n(body["elapsedMs"]) > 0 { rows.append(Row(label: "Time", value: took(n(body["elapsedMs"])), mono: true)) }
        let used = n(body["tokensUsed"]), budget = n(body["tokenBudget"])
        if used > 0 || budget > 0 {
            rows.append(Row(label: "Tokens", value: StepText.tokens(used) + (budget > 0 ? " of " + StepText.tokens(budget) : ""), mono: true))
        }
        return rows
    }

    /// How long the goal took: 48s, 8m 32s, 1h 05m.
    public static func took(_ ms: Double) -> String {
        let s = max(0, Int((ms / 1000).rounded()))
        if s < 60 { return "\(s)s" }
        let m = s / 60
        func pad(_ n: Int) -> String { n < 10 ? "0\(n)" : String(n) }
        return m < 60 ? "\(m)m \(pad(s % 60))s" : "\(m / 60)h \(pad(m % 60))m"
    }

    /// The divider's parts: "Goal complete", then the time and the turns the agent added, when there were any.
    public static func end(_ body: JSONValue) -> (title: String, time: String?, turns: String?) {
        let word = worded(body["end"]?.stringValue ?? "").lowercased()
        var time: String?, turns: String?
        if case .number(let ms)? = body["elapsedMs"], ms > 0 { time = took(ms) }
        if let n = body["continuations"]?.intValue, n > 0 { turns = n == 1 ? "1 continuation" : "\(n) continuations" }
        return ("Goal " + (word.isEmpty ? "ended" : word), time, turns)
    }
}

/// An edit to one or more files, as its row reads it.
public struct FileChangeStep: Hashable, Sendable {
    public struct Change: Hashable, Sendable {
        public var path: String
        public var kind: String
        public var diff: String
        public var label: String { FileChangeStep.label(kind) }
    }

    public var changes: [Change]
    public var added: Int
    public var removed: Int
    public var error: String?

    public init(_ body: JSONValue) {
        if case .array(let list)? = body["changes"] {
            changes = list.map { Change(path: $0["path"]?.stringValue ?? "", kind: $0["kind"]?.stringValue ?? "",
                                        diff: $0["diff"]?.stringValue ?? "") }
        } else {
            changes = []
        }
        var added = 0, removed = 0
        for change in changes {
            for line in change.diff.split(separator: "\n", omittingEmptySubsequences: false) {
                if line.hasPrefix("+") && !line.hasPrefix("+++") { added += 1 }
                else if line.hasPrefix("-") && !line.hasPrefix("---") { removed += 1 }
            }
        }
        self.added = added
        self.removed = removed
        error = body["error"]?.stringValue.flatMap { $0.isEmpty ? nil : $0 }
    }

    static func label(_ kind: String) -> String {
        ["add": "New", "update": "Edited", "delete": "Deleted", "move": "Moved"][kind] ?? "Changed"
    }

    public var label: String { changes.count == 1 ? changes[0].label : "Changed" }

    public var summary: String {
        let what = changes.count == 1 ? changes[0].path : "\(changes.count) files"
        return added > 0 || removed > 0 ? "\(what)  +\(added) \u{2212}\(removed)" : what
    }

    /// Whether the row opens: several files, a diff, an error, or a finished step that says it has no diff.
    public func showsChanges(status: String) -> Bool {
        changes.count > 1 || changes.contains { !$0.diff.isEmpty } || error != nil || status == "completed"
    }

    public func hasDetail(status: String) -> Bool {
        (showsChanges(status: status) && !changes.isEmpty) || error != nil
    }
}

/// A system line's colour and mark: a danger tone wins, then a warning level.
public enum NoticeTone: Sendable {
    case danger, warning, muted

    public static func of(_ body: JSONValue) -> NoticeTone {
        if body["tone"]?.stringValue == "danger" { return .danger }
        return body["level"]?.stringValue == "warning" ? .warning : .muted
    }
}
