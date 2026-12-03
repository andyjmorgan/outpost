import Foundation

/// Git activity read from a command step's text and output, for a card of its own in place of the command row.
/// Only a command made of git alone (with `cd` and staging around it) takes a card; anything not understood is nil.
public struct GitActivity: Hashable, Sendable {
    public enum Op: String, Sendable, CaseIterable {
        case commit, push, pull, `switch`, merge, rebase, stash, tag
    }

    public enum Tone: String, Sendable { case ok, warn, danger }

    public enum Joiner: String, Sendable { case arrow, onto }

    public var op: Op
    public var label: String
    public var tone: Tone
    public var sha: String?
    public var subject: String?
    public var from: String?
    public var to: String?
    public var joiner: Joiner?
    public var fresh = false
    public var branch: String?
    public var range: String?
    public var files: Int?
    public var additions: Int?
    public var deletions: Int?
    public var note: String?
    public var conflicts: [String]?
    public var error: String?
    public var elsewhere = false

    public init(op: Op, label: String, tone: Tone, sha: String? = nil, subject: String? = nil, from: String? = nil,
                to: String? = nil, joiner: Joiner? = nil, fresh: Bool = false, branch: String? = nil, range: String? = nil,
                files: Int? = nil, additions: Int? = nil, deletions: Int? = nil, note: String? = nil,
                conflicts: [String]? = nil, error: String? = nil, elsewhere: Bool = false) {
        self.op = op
        self.label = label
        self.tone = tone
        self.sha = sha
        self.subject = subject
        self.from = from
        self.to = to
        self.joiner = joiner
        self.fresh = fresh
        self.branch = branch
        self.range = range
        self.files = files
        self.additions = additions
        self.deletions = deletions
        self.note = note
        self.conflicts = conflicts
        self.error = error
        self.elsewhere = elsewhere
    }

    /// A card that opens the commit it made.
    public var opensCommit: Bool { op == .commit && sha != nil && tone == .ok && !elsewhere }
}

// MARK: - Regular expressions

private struct RX: @unchecked Sendable {
    let re: NSRegularExpression

    init(_ pattern: String, lines: Bool = false) {
        re = try! NSRegularExpression(pattern: pattern, options: lines ? [.anchorsMatchLines] : [])
    }

    func test(_ s: String) -> Bool {
        re.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) != nil
    }

    func first(_ s: String) -> [String?]? {
        re.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)).map { groups($0, s) }
    }

    func all(_ s: String) -> [[String?]] {
        re.matches(in: s, range: NSRange(s.startIndex..., in: s)).map { groups($0, s) }
    }

    private func groups(_ m: NSTextCheckingResult, _ s: String) -> [String?] {
        (0..<m.numberOfRanges).map { i in Range(m.range(at: i), in: s).map { String(s[$0]) } }
    }
}

private extension Optional where Wrapped == String {
    /// JavaScript's truthiness for a string that may be missing.
    var nonEmpty: String? { self.flatMap { $0.isEmpty ? nil : $0 } }
}

// MARK: - The command

struct ChainPart: Equatable {
    var words: [String]
    var joined: String
}

extension GitActivity {
    /// A command's words, segment by segment, split at && || ; | and newlines outside quotes.
    public static func segments(_ command: String) -> [[String]] {
        chain(command).parts.map(\.words)
    }

    static func chain(_ command: String) -> (parts: [ChainPart], trailing: String) {
        var out: [ChainPart] = []
        var joined = ""
        var words: [String] = []
        var word = ""
        var has = false
        func end() {
            if has { words.append(word) }
            word = ""
            has = false
        }
        func cut(_ next: String) {
            end()
            if !words.isEmpty {
                out.append(ChainPart(words: words, joined: joined))
                words = []
                joined = next
            } else if joined.isEmpty {
                joined = next
            }
        }
        var heredocs: [String] = []
        let s = Array(command.unicodeScalars)
        let n = s.count
        func at(_ i: Int) -> Unicode.Scalar? { i >= 0 && i < n ? s[i] : nil }
        func text(_ from: Int, _ to: Int) -> String {
            let lo = max(0, min(from, n)), hi = max(lo, min(to, n))
            var v = String.UnicodeScalarView()
            v.append(contentsOf: s[lo..<hi])
            return String(v)
        }
        func scalarSpan(_ r: NSRange, in str: String) -> (start: Int, length: Int) {
            guard let range = Range(r, in: str) else { return (0, 0) }
            let start = str.unicodeScalars.distance(from: str.startIndex, to: range.lowerBound)
            return (start, str.unicodeScalars.distance(from: range.lowerBound, to: range.upperBound))
        }
        var i = 0
        while i < n {
            let c = s[i]
            if c == "\\" && i + 1 < n {
                if s[i + 1] != "\n" {
                    word.unicodeScalars.append(s[i + 1])
                    has = true
                }
                i += 1
            } else if c == "'" {
                var close = n
                if let j = (i + 1..<max(i + 1, n)).first(where: { s[$0] == "'" }) { close = j }
                word += text(i + 1, close)
                has = true
                i = close
            } else if c == "\"" {
                var j = i + 1
                var depth = 0
                while j < n {
                    if s[j] == "\\" {
                        if let next = at(j + 1) { word.unicodeScalars.append(next) }
                        j += 2
                        continue
                    }
                    if s[j] == "$" && at(j + 1) == "(" { depth += 1 } else if s[j] == ")" && depth > 0 { depth -= 1 } else if s[j] == "\"" && depth == 0 { break }
                    word.unicodeScalars.append(s[j])
                    j += 1
                }
                has = true
                i = j
            } else if c == "$" && at(i + 1) == "(" {
                var depth = 0
                var j = i
                while j < n {
                    if s[j] == "(" { depth += 1 } else if s[j] == ")" {
                        depth -= 1
                        if depth == 0 { break }
                    }
                    j += 1
                }
                word += text(i, j + 1)
                has = true
                i = j
            } else if c == "<" && at(i + 1) == "<" && at(i + 2) != "<" {
                let rest = text(i, n)
                if let m = heredocStart.re.firstMatch(in: rest, range: NSRange(rest.startIndex..., in: rest)),
                   let tag = Range(m.range(at: 2), in: rest) {
                    heredocs.append(String(rest[tag]))
                    i += scalarSpan(m.range, in: rest).length - 1
                } else {
                    word.unicodeScalars.append(c)
                }
            } else if c == "\n" {
                cut(";")
                while !heredocs.isEmpty {
                    let tag = heredocs.removeFirst()
                    let re = RX("^\\s*" + NSRegularExpression.escapedPattern(for: tag) + "\\s*$", lines: true)
                    let rest = text(i + 1, n)
                    if let m = re.re.firstMatch(in: rest, range: NSRange(rest.startIndex..., in: rest)) {
                        let span = scalarSpan(m.range, in: rest)
                        i = i + 1 + span.start + span.length - 1
                    } else {
                        i = n
                    }
                }
            } else if c == "&" && (at(i - 1) == ">" || at(i - 1) == "<" || at(i + 1) == ">") {
                word.unicodeScalars.append(c)
                has = true
            } else if c == ";" || c == "&" || c == "|" {
                let doubled = at(i + 1) == c && c != ";"
                let op = doubled ? String(c) + String(c) : String(c)
                cut(op)
                if doubled { i += 1 }
            } else if c == "#" && !has {
                let j = (i..<n).first { s[$0] == "\n" } ?? n
                i = j - 1
            } else if c == " " || c == "\t" {
                end()
            } else {
                word.unicodeScalars.append(c)
                has = true
            }
            i += 1
        }
        end()
        let trailing = words.isEmpty ? joined : ""
        cut("")
        return (out, trailing)
    }

    private struct Call {
        let op: Op
        let args: [String]
    }

    private struct Calls {
        var calls: [Call] = []
        var steps = 0
        var elsewhere = false
    }

    private static let shells = RX("^(?:/(?:usr/)?bin/)?(?:ba|z|da)?sh$")
    private static let staging: Set<String> = ["add", "rm", "mv"]
    private static let ops: [String: Op] = ["commit": .commit, "push": .push, "pull": .pull, "checkout": .switch, "switch": .switch,
                                            "merge": .merge, "rebase": .rebase, "stash": .stash, "tag": .tag]

    /// The git steps a command takes, or nil when it does anything besides git.
    private static func gitCalls(_ command: String) -> Calls? {
        var found = Calls()
        let (parts, trailing) = chain(command)
        if trailing == "&" { return nil }
        // Codex shows the steps of `git add -A && git commit` joined with ` | `, so a pipe is taken only out of staging.
        if parts.enumerated().contains(where: { $0.offset > 0 && $0.element.joined != "&&" && $0.element.joined != "|" }) { return nil }
        var staged = false
        for part in parts {
            var words = part.words
            if part.joined == "|" && !staged { return nil }
            staged = false
            while let first = words.first, assignment.test(first) {
                if gitPlace.test(first) { found.elsewhere = true }
                words.removeFirst()
            }
            if words.isEmpty { continue }
            if shells.test(words[0]), words.count == 3, shellFlag.test(words[1]) {
                guard let inner = gitCalls(words[2]) else { return nil }
                found.calls += inner.calls
                found.steps += inner.steps
                found.elsewhere = found.elsewhere || inner.elsewhere
                continue
            }
            if words[0] == "cd" {
                found.elsewhere = true
                found.steps += 1
                continue
            }
            if words[0] != "git" && !words[0].hasSuffix("/git") { return nil }
            words = unredirected(words)
            var k = 1
            while k < words.count && words[k].hasPrefix("-") {
                if words[k].hasPrefix("-C") || words[k].hasPrefix("--git-dir") || words[k].hasPrefix("--work-tree") { found.elsewhere = true }
                k += words[k] == "-C" || words[k] == "-c" ? 2 : 1
            }
            guard k < words.count else { return nil }
            let sub = words[k]
            found.steps += 1
            if staging.contains(sub) {
                staged = true
                continue
            }
            guard let op = ops[sub] else { return nil }
            found.calls.append(Call(op: op, args: Array(words[(k + 1)...])))
        }
        return found
    }

    private static let heredocStart = RX("^<<-?\\s*(['\"]?)([A-Za-z_][A-Za-z0-9_]*)\\1")
    private static let assignment = RX("^[A-Za-z_][A-Za-z0-9_]*=")
    private static let gitPlace = RX("^GIT_(DIR|WORK_TREE)=")
    private static let shellFlag = RX("^-[a-z]*c$")
    private static let redirection = RX("^(?:\\d*|&)(?:>>?|<)(&?)(.*)$")

    /// A segment's words without its redirections (2>&1, >log, 2> /dev/null), which are no arguments.
    private static func unredirected(_ words: [String]) -> [String] {
        var out: [String] = []
        var i = 0
        while i < words.count {
            if let m = redirection.first(words[i]) {
                if m[1].nonEmpty == nil && m[2].nonEmpty == nil { i += 1 }
            } else {
                out.append(words[i])
            }
            i += 1
        }
        return out
    }

    private static let bundle = RX("^-[A-Za-z]{2,}$")

    /// The arguments that are not options (nor the values of the options that take one).
    private static func positional(_ args: [String], _ valued: [String] = []) -> [String] {
        var out: [String] = []
        var i = 0
        while i < args.count {
            let a = args[i]
            if a == "--" {
                out += args[(i + 1)...]
                break
            }
            if a.hasPrefix("-") {
                if valued.contains(a) || (bundle.test(a) && valued.contains("-" + String(a.last!))) { i += 1 }
                i += 1
                continue
            }
            out.append(a)
            i += 1
        }
        return out
    }

    private static func has(_ args: [String], _ flags: String...) -> Bool {
        args.contains { a in flags.contains(a) || flags.contains { f in f.hasPrefix("--") && a.hasPrefix(f + "=") } }
    }

    // MARK: - The output

    private static func lines(_ output: String) -> [String] {
        output.replacingOccurrences(of: "\r", with: "").components(separatedBy: "\n")
    }

    private static let exitLine = RX("^Exit code \\d+$")
    private static let fatalLine = RX("^(fatal|error):")
    private static let rejectedLine = RX("^!\\s*\\[(remote )?rejected\\]")
    private static let nothingLine = RX("^(nothing to commit|no changes added to commit|nothing added to commit)")
    private static let hintLine = RX("^(hint|warning):")
    private static let fatalPrefix = RX("^(fatal|error):\\s*")

    /// Git's line saying what went wrong: an error or fatal, else the first that is not a hint.
    public static func errorLine(_ output: String) -> String {
        let all = lines(output).map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty && !exitLine.test($0) }
        let pick = all.first(where: fatalLine.test) ?? all.first(where: rejectedLine.test) ?? all.first(where: nothingLine.test)
            ?? all.first { !hintLine.test($0) }
        let line = pick ?? ""
        return fatalPrefix.re.stringByReplacingMatches(in: line, range: NSRange(line.startIndex..., in: line), withTemplate: "")
    }

    private static let statLine = RX("^\\s*(\\d+) files? changed(?:, (\\d+) insertions?\\(\\+\\))?(?:, (\\d+) deletions?\\(-\\))?", lines: true)

    private static func stat(_ output: String, into a: inout GitActivity) {
        guard let m = statLine.first(output) else { return }
        a.files = Int(m[1] ?? "") ?? 0
        a.additions = Int(m[2] ?? "") ?? 0
        a.deletions = Int(m[3] ?? "") ?? 0
    }

    private static let conflictLine = RX("^CONFLICT \\([^)]*\\): (?:Merge conflict in (.+?)\\s*$|(.+?) (?:deleted|added|renamed|modified) in |(\\S+))", lines: true)

    private static func conflicts(_ output: String) -> [String] {
        conflictLine.all(output).compactMap { $0[1] ?? $0[2] ?? $0[3] }
    }

    private static let pushedNothing = RX("^Everything up-to-date$", lines: true)
    private static let upToDate = RX("^Already up[ -]to[ -]date\\.?$", lines: true)
    private static let dotGit = RX("\\.git/?$")
    private static let hosted = RX("^[^/]+:|^[a-z+]+://")

    /// A remote's address said briefly: owner/repo for a hosted one, the folder's name for a path.
    static func shortRemote(_ target: String) -> String {
        var path = dotGit.re.stringByReplacingMatches(in: target, range: NSRange(target.startIndex..., in: target), withTemplate: "")
        if path.hasSuffix("/") { path.removeLast() }
        let parts = path.split(whereSeparator: { $0 == "/" || $0 == ":" }).map(String.init).filter { $0 != ".." && $0 != "." }
        return hosted.test(target) ? parts.suffix(2).joined(separator: "/") : parts.last ?? target
    }

    private static func label(_ op: Op) -> String {
        switch op {
        case .commit: "Commit"
        case .push: "Push"
        case .pull: "Pull"
        case .switch: "Switch"
        case .merge: "Merge"
        case .rebase: "Rebase"
        case .stash: "Stash"
        case .tag: "Tag"
        }
    }

    private static let commitHead = RX("^\\[(.+?)(?: \\(root-commit\\))? ([0-9a-f]{7,40})\\] (.*)$", lines: true)

    private static func commit(_ args: [String], _ out: String, _ failed: Bool) -> GitActivity? {
        let label = has(args, "--amend") ? "Amend" : "Commit"
        guard let head = commitHead.first(out) else {
            return failed ? GitActivity(op: .commit, label: label + " failed", tone: .danger, error: errorLine(out)) : nil
        }
        var a = GitActivity(op: .commit, label: label, tone: .ok, sha: head[2], subject: head[3],
                            branch: head[1] == "detached HEAD" ? nil : head[1])
        stat(out, into: &a)
        return a
    }

    private static let ref = RX("^\\s*([+*!= -]?)\\s*(\\[[^\\]]+\\]|[0-9a-f]{7,40}\\.\\.\\.?[0-9a-f]{7,40})\\s+(\\S+)\\s+->\\s+(\\S+)(?:\\s+\\((.+)\\))?\\s*$")
    private static let toLine = RX("^To (\\S+)", lines: true)
    private static let headRefspec = RX("^\\+?HEAD:")

    private static func push(_ args: [String], _ out: String, _ failed: Bool) -> GitActivity? {
        let pos = positional(args, ["-o", "--push-option", "--repo", "--receive-pack", "--exec"])
        let target = toLine.first(out)?[1] ?? nil
        let remote = pos.first ?? target.map(shortRemote)
        let refs = lines(out).compactMap { ref.first($0) }
        let forced = { (m: [String?]) in m[1] == "+" || (m[5] ?? "").contains("forced") }
        let chosen = refs.first { $0[1] == "!" } ?? refs.first(where: forced) ?? refs.first { !($0[2] ?? "").contains("tag") } ?? refs.first
        func whereTo(_ dst: String, _ src: String) -> String? {
            guard let remote else { return dst }
            return dst == src || dst.isEmpty ? remote : "\(remote)/\(dst)"
        }
        if let m = chosen {
            let flag = m[1] ?? "", what = m[2] ?? "", head = m[3] ?? "", dst = m[4] ?? "", why = m[5]
            let src = head == "HEAD" && !args.contains(where: headRefspec.test) ? dst : head
            var base = GitActivity(op: .push, label: "Push", tone: .ok, from: src, to: whereTo(dst, src), joiner: .arrow)
            if flag == "!" || what.contains("rejected") {
                base.label = "Push rejected"
                base.tone = .danger
                base.error = (m[0] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                return base
            }
            var done = base
            if what == "[deleted]" {
                done.from = dst
                done.to = remote
                done.note = "Deleted from the remote"
            } else if what == "[new tag]" {
                done.to = remote
                done.fresh = true
                done.note = "New tag"
            } else if flag == "+" || (why ?? "").contains("forced") {
                done.label = "Force push"
                done.tone = .danger
                done.range = what
                done.note = "Forced"
            } else if what == "[new branch]" {
                done.fresh = true
                done.note = out.contains("set up to track") ? "New branch, tracking " + (remote ?? "the remote") : "New branch"
            } else {
                done.range = what
            }
            if failed {
                done.label = "Push failed"
                done.tone = .danger
                done.error = errorLine(out)
            }
            return done
        }
        let from = pos.count > 1 ? pos[1] : nil
        if failed { return GitActivity(op: .push, label: "Push failed", tone: .danger, from: from, to: remote, joiner: .arrow, error: errorLine(out)) }
        if pushedNothing.test(out) {
            return GitActivity(op: .push, label: "Push", tone: .ok, from: from, to: remote, joiner: .arrow, note: "Already up to date")
        }
        return nil
    }

    private static let fetchedBranch = RX("^\\s*\\*\\s+branch\\s+(\\S+)\\s+->\\s+FETCH_HEAD", lines: true)
    private static let trackingRef = RX("^\\s+[0-9a-f]{7,40}\\.\\.[0-9a-f]{7,40}\\s+\\S+\\s+->\\s+(\\S+/\\S+)$", lines: true)
    private static let fromLine = RX("^From (\\S+)", lines: true)
    private static let updating = RX("^Updating ([0-9a-f]{7,40}\\.\\.[0-9a-f]{7,40})$", lines: true)
    private static let fastForward = RX("^Fast-forward$", lines: true)
    private static let mergeMade = RX("^Merge made by", lines: true)
    private static let rebased = RX("^Successfully rebased", lines: true)

    private static func pull(_ args: [String], _ out: String, _ failed: Bool) -> GitActivity? {
        let pos = positional(args, ["-s", "--strategy", "-X", "--strategy-option", "--depth"])
        let fetched = fetchedBranch.first(out)?[1] ?? nil
        let tracking = trackingRef.first(out)?[1] ?? nil
        let fromURL = fromLine.first(out)?[1] ?? nil
        let remote = pos.first ?? (fromURL != nil && fetched != nil ? shortRemote(fromURL!) : nil)
        let branch = pos.count > 1 ? pos[1] : fetched
        let from: String? = if let remote, let branch { "\(remote)/\(branch)" } else { tracking ?? remote ?? branch }
        var base = GitActivity(op: .pull, label: "Pull", tone: .ok, from: from, joiner: .arrow)
        let hit = conflicts(out)
        if !hit.isEmpty {
            base.label = "Pull conflict"
            base.tone = .warn
            base.conflicts = hit
            return base
        }
        if failed {
            base.label = "Pull failed"
            base.tone = .danger
            base.error = errorLine(out)
            return base
        }
        if upToDate.test(out) {
            base.note = "Already up to date"
            return base
        }
        let range = updating.first(out)?[1] ?? nil
        let how: String? = fastForward.test(out) ? "Fast-forward" : mergeMade.test(out) ? "Merged" : rebased.test(out) ? "Rebased" : nil
        if range == nil && how == nil { return nil }
        base.range = range
        base.note = range == nil ? how : nil
        stat(out, into: &base)
        return base
    }

    private static let restored = RX("^Updated \\d+ paths? from", lines: true)
    private static let switched = RX("^Switched to (a new )?branch '(.+)'$", lines: true)
    private static let alreadyOn = RX("^Already on '(.+)'$", lines: true)
    private static let detachedAt = RX("^HEAD is now at ([0-9a-f]{7,40}) (.*)$", lines: true)

    private static func created(_ args: [String], _ flags: [String]) -> String? {
        args.indices.first { $0 > 0 && flags.contains(args[$0 - 1]) && !args[$0].isEmpty }.map { args[$0] }
    }

    private static func switching(_ args: [String], _ out: String, _ failed: Bool) -> GitActivity? {
        if args.contains("--") || restored.test(out) { return nil }
        let flags = ["-b", "-B", "-c", "-C", "--orphan"]
        let pos = positional(args, flags)
        let to = created(args, flags) ?? pos.first
        if failed { return GitActivity(op: .switch, label: "Switch failed", tone: .danger, to: to, error: errorLine(out)) }
        if let m = switched.first(out) {
            return GitActivity(op: .switch, label: "Switch", tone: .ok, to: m[2], fresh: m[1].nonEmpty != nil)
        }
        if let m = alreadyOn.first(out) {
            return GitActivity(op: .switch, label: "Switch", tone: .ok, to: m[1], note: "Already there")
        }
        if let d = detachedAt.first(out) {
            return GitActivity(op: .switch, label: "Switch", tone: .ok, sha: d[1], subject: d[2], to: to ?? d[1], note: "Detached")
        }
        return nil
    }

    private static func merge(_ args: [String], _ out: String, _ failed: Bool) -> GitActivity? {
        if has(args, "--abort") {
            return failed ? GitActivity(op: .merge, label: "Merge failed", tone: .danger, error: errorLine(out))
                : GitActivity(op: .merge, label: "Merge", tone: .ok, note: "Aborted")
        }
        if has(args, "--continue", "--squash") { return nil }
        let from = positional(args, ["-m", "--message", "-F", "--file", "-s", "--strategy", "-X", "--strategy-option"]).first
        var base = GitActivity(op: .merge, label: "Merge", tone: .ok, from: from)
        let hit = conflicts(out)
        if !hit.isEmpty {
            base.label = "Merge conflict"
            base.tone = .warn
            base.conflicts = hit
            return base
        }
        if failed {
            base.label = "Merge failed"
            base.tone = .danger
            base.error = errorLine(out)
            return base
        }
        if upToDate.test(out) {
            base.note = "Already up to date"
            return base
        }
        let ff = fastForward.test(out)
        if !ff && !mergeMade.test(out) { return nil }
        base.note = ff ? "Fast-forward" : nil
        stat(out, into: &base)
        return base
    }

    private static let rebaseDone = RX("^Successfully rebased and updated refs/heads/(\\S+?)\\.?$", lines: true)
    private static let rebaseSame = RX("^Current branch (\\S+) is up to date\\.$", lines: true)

    private static func rebase(_ args: [String], _ out: String, _ failed: Bool) -> GitActivity? {
        if has(args, "--abort") {
            return failed ? GitActivity(op: .rebase, label: "Rebase failed", tone: .danger, error: errorLine(out))
                : GitActivity(op: .rebase, label: "Rebase", tone: .ok, note: "Aborted")
        }
        if has(args, "-i", "--interactive", "--edit-todo", "--show-current-patch") { return nil }
        let pos = positional(args, ["--onto", "-s", "--strategy", "-X", "--strategy-option", "--exec", "-x"])
        let done = rebaseDone.first(out)?[1] ?? nil
        let onto: String?
        if let i = args.firstIndex(of: "--onto") {
            onto = i + 1 < args.count ? args[i + 1] : nil
        } else {
            onto = args.first { $0.hasPrefix("--onto=") }.map { String($0.dropFirst(7)) } ?? pos.first
        }
        var base = GitActivity(op: .rebase, label: "Rebase", tone: .ok, from: done ?? (pos.count > 1 ? pos[1] : nil), to: onto, joiner: .onto)
        let hit = conflicts(out)
        if !hit.isEmpty {
            base.label = "Rebase conflict"
            base.tone = .warn
            base.conflicts = hit
            return base
        }
        if failed {
            base.label = "Rebase failed"
            base.tone = .danger
            base.error = errorLine(out)
            return base
        }
        if let same = rebaseSame.first(out) {
            base.from = same[1]
            base.note = "Already up to date"
            return base
        }
        return done != nil ? base : nil
    }

    private static let digits = RX("^\\d+$")
    private static let noChanges = RX("^No local changes to save$", lines: true)
    private static let saved = RX("^Saved working directory and index state (.*)$", lines: true)
    private static let droppedName = RX("Dropped (stash@\\{\\d+\\})")
    private static let dropped = RX("^Dropped (\\S+) \\(([0-9a-f]{7,40})\\)$", lines: true)

    private static func stash(_ args: [String], _ out: String, _ failed: Bool) -> GitActivity? {
        let sub = args.first.flatMap { $0.hasPrefix("-") ? nil : $0 } ?? "push"
        let ref = positional(Array(args.dropFirst())).first
        let name = ref.map { digits.test($0) ? "stash@{\($0)}" : $0 } ?? "stash@{0}"
        switch sub {
        case "push", "save":
            if failed { return GitActivity(op: .stash, label: "Stash failed", tone: .danger, error: errorLine(out)) }
            if noChanges.test(out) { return GitActivity(op: .stash, label: "Stash", tone: .ok, note: "Nothing to stash") }
            return (saved.first(out)?[1] ?? nil).map { GitActivity(op: .stash, label: "Stash", tone: .ok, subject: $0) }
        case "pop", "apply":
            let label = sub == "pop" ? "Stash pop" : "Stash apply"
            let hit = conflicts(out)
            if !hit.isEmpty { return GitActivity(op: .stash, label: label + " conflict", tone: .warn, from: name, conflicts: hit) }
            if failed { return GitActivity(op: .stash, label: label + " failed", tone: .danger, from: name, error: errorLine(out)) }
            return GitActivity(op: .stash, label: label, tone: .ok, from: (droppedName.first(out)?[1] ?? nil) ?? name)
        case "drop":
            if failed { return GitActivity(op: .stash, label: "Stash drop failed", tone: .danger, error: errorLine(out)) }
            guard let m = dropped.first(out), let sha = m[2] else { return nil }
            return GitActivity(op: .stash, label: "Stash drop", tone: .ok, sha: String(sha.prefix(7)), from: m[1])
        default:
            return nil
        }
    }

    private static let tagCount = RX("^-n\\d*$")
    private static let tagListing = RX("^-[A-Za-z]*[lnv][A-Za-z0-9]*$")
    private static let deletedTag = RX("^Deleted tag '(.+)' \\(was ([0-9a-f]{7,40})\\)$", lines: true)
    private static let hex = RX("^[0-9a-f]{7,40}$")

    private static func tag(_ args: [String], _ out: String, _ failed: Bool) -> GitActivity? {
        if args.contains(where: { tagCount.test($0) || tagListing.test($0) })
            || has(args, "-l", "--list", "-v", "--verify", "--contains", "--no-contains", "--points-at", "--merged", "--no-merged", "--sort", "--format") {
            return nil
        }
        let pos = positional(args, ["-m", "--message", "-F", "--file", "-u", "--local-user", "--cleanup"])
        if has(args, "-d", "--delete") {
            if failed { return GitActivity(op: .tag, label: "Tag delete failed", tone: .danger, from: pos.first, error: errorLine(out)) }
            guard let m = deletedTag.first(out) else { return nil }
            return GitActivity(op: .tag, label: "Tag deleted", tone: .ok, sha: m[2], from: m[1])
        }
        guard let name = pos.first else { return nil }
        if failed { return GitActivity(op: .tag, label: "Tag failed", tone: .danger, from: name, error: errorLine(out)) }
        let sha = pos.count > 1 && hex.test(pos[1]) ? pos[1] : nil
        return GitActivity(op: .tag, label: "Tag", tone: .ok, sha: sha, from: name, fresh: true)
    }

    private static func parse(_ call: Call, _ out: String, failed: Bool) -> GitActivity? {
        switch call.op {
        case .commit: commit(call.args, out, failed)
        case .push: push(call.args, out, failed)
        case .pull: pull(call.args, out, failed)
        case .switch: switching(call.args, out, failed)
        case .merge: merge(call.args, out, failed)
        case .rebase: rebase(call.args, out, failed)
        case .stash: stash(call.args, out, failed)
        case .tag: tag(call.args, out, failed)
        }
    }

    /// What is known before a step has finished: the kind of step, and what its arguments name.
    private static func pending(_ call: Call) -> GitActivity {
        let args = call.args
        let pos = positional(args, ["-m", "--message", "-F", "--file", "-b", "-B", "-c", "-C", "-s", "-X", "--onto", "-o"])
        var base = GitActivity(op: call.op, label: call.op == .commit && has(args, "--amend") ? "Amend" : label(call.op), tone: .ok)
        let first = pos.first, second = pos.count > 1 ? pos[1] : nil
        switch call.op {
        case .commit:
            let msg: String?
            if let i = args.firstIndex(where: { $0 == "-m" || $0 == "--message" }) {
                msg = i + 1 < args.count ? args[i + 1] : nil
            } else {
                msg = args.first { $0.hasPrefix("--message=") }.map { String($0.dropFirst(10)) }
            }
            if let msg = msg.nonEmpty, !msg.hasPrefix("$(") {
                base.subject = msg.components(separatedBy: "\n").first
            }
        case .push:
            base.from = second
            base.to = first
            base.joiner = .arrow
        case .pull:
            base.from = if let first, let second { "\(first)/\(second)" } else { first }
        case .switch:
            let made = args.indices.first { $0 > 0 && ["-b", "-B", "-c", "-C"].contains(args[$0 - 1]) }.map { args[$0] }
            base.to = made ?? first
            base.fresh = made != nil
        case .merge:
            base.from = first
        case .rebase:
            base.to = first
            base.joiner = .onto
        case .stash:
            base.label = first == "pop" ? "Stash pop" : first == "apply" ? "Stash apply" : "Stash"
        case .tag:
            base.from = first
        }
        return base
    }

    private static let gitWord = RX("\\bgit\\b")
    private static let shortDryRun = RX("^-[A-Za-z]*n[A-Za-z]*$")
    private static let hidesOutcome = RX("^(Applying autostash resulted in conflicts|Squash commit -- not updating HEAD)", lines: true)
    private static let shared: Set<Op> = [.commit, .pull, .merge, .rebase, .stash]

    /// The git activity of a command step, one entry for each step that changes the repository
    /// (`git commit … && git push` is two). Nil when the command is not git alone, or its output is not understood.
    public static func read(command: String, output: String, status: String) -> [GitActivity]? {
        guard ["completed", "failed", "running"].contains(status), gitWord.test(command),
              let found = gitCalls(command), !found.calls.isEmpty else { return nil }
        let calls = found.calls
        if calls.contains(where: { has($0.args, "--dry-run") || ($0.op == .push && $0.args.contains(where: shortDryRun.test)) }) { return nil }
        if Set(calls.map(\.op)).count != calls.count { return nil }
        if calls.filter({ shared.contains($0.op) }).count > 1 { return nil }
        if calls.contains(where: { $0.op == .pull }) && calls.contains(where: { $0.op == .push }) { return nil }
        func place(_ a: GitActivity) -> GitActivity {
            var a = a
            if found.elsewhere { a.elsewhere = true }
            return a
        }
        if status == "running" { return calls.map { place(pending($0)) } }
        if hidesOutcome.test(output) { return nil }
        var out: [GitActivity] = []
        if status == "completed" {
            if RX("^(fatal|error):", lines: true).test(output) { return nil }
            for call in calls {
                guard let ran = parse(call, output, failed: false) else { return nil }
                out.append(place(ran))
            }
            return out
        }
        if found.steps == 1 {
            return parse(calls[0], output, failed: true).map { [place($0)] }
        }
        let failing = calls.indices.filter { fails[calls[$0].op]!.test(output) }
        guard failing.count == 1 else { return nil }
        for (i, call) in calls.enumerated() {
            if i == failing[0] {
                guard let why = parse(call, output, failed: true) else { return nil }
                out.append(place(why))
                return out
            }
            guard let ran = parse(call, output, failed: false), ran.tone == .ok, !silent(call) else { return nil }
            out.append(place(ran))
        }
        return nil
    }

    /// What git says when each kind of step fails, for telling which step of a chain it was.
    private static let fails: [Op: RX] = [
        .commit: RX("^(nothing to commit|no changes added to commit|nothing added to commit|Aborting commit)|^(error|fatal): (could not commit|cannot do a partial commit|Committing is not possible|You have not concluded)", lines: true),
        .push: RX("^error: failed to push some refs|^\\s*!\\s*\\[(remote )?rejected\\]|^fatal: The current branch \\S+ has no upstream", lines: true),
        .pull: RX("^(fatal|error): (Not possible to fast-forward|Need to specify how to reconcile|couldn't find remote ref)|would be overwritten by merge|^CONFLICT", lines: true),
        .switch: RX("^error: (pathspec .* did not match|Your local changes to the following files would be overwritten by checkout)|^fatal: (invalid reference|a branch named .* already exists|'.+' is already (checked out|used by worktree))", lines: true),
        .merge: RX("not something we can merge|would be overwritten by merge|refusing to merge unrelated histories|There is no merge to abort|^Automatic merge failed|^CONFLICT", lines: true),
        .rebase: RX("could not apply|^(error|fatal): cannot rebase|No rebase in progress|invalid upstream|^CONFLICT", lines: true),
        .stash: RX("No stash entries found|is not a valid reference|would be overwritten by merge|^CONFLICT", lines: true),
        .tag: RX("^fatal: tag '.+' already exists|^error: tag '.+' not found|^fatal: Failed to resolve", lines: true),
    ]

    /// A step whose success prints nothing, so a failed chain cannot show that it ran.
    private static func silent(_ c: Call) -> Bool {
        (c.op == .tag && !has(c.args, "-d", "--delete")) || ((c.op == .merge || c.op == .rebase) && has(c.args, "--abort"))
    }
}
