import Foundation
import Observation
import OutpostTransport

public enum TokenCount {
    public static func short(_ n: Int) -> String {
        if n >= 1_000_000 { return fixed(Double(n) / 1_000_000, digits: n >= 10_000_000 ? 0 : 1) + "M" }
        if n >= 1000 { return fixed(Double(n) / 1000, digits: n >= 100_000 ? 0 : 1) + "k" }
        return String(n)
    }

    /// Matches JavaScript's `toFixed`, which the web prints with.
    private static func fixed(_ value: Double, digits: Int) -> String {
        let scale = digits == 0 ? 1.0 : 10.0
        let rounded = (value * scale).rounded(.toNearestOrAwayFromZero) / scale
        return String(format: "%.\(digits)f", rounded)
    }

    public static func percent(used: Int, window: Int) -> Int? {
        guard window > 0 else { return nil }
        return min(100, Int((100 * Double(used) / Double(window)).rounded()))
    }

    public static func contextAside(used: Int, window: Int) -> String {
        let base = "\(short(used)) of \(short(window))"
        return percent(used: used, window: window).map { "\(base) · \($0)%" } ?? base
    }

    public static func inOut(_ usage: SessionUsage) -> String {
        "\(short(usage.input + usage.cacheRead + usage.cacheWrite)) in · \(short(usage.output)) out"
    }

    public static func extras(_ context: SessionContext) -> String? {
        let parts = [
            context.mcpTools > 0 ? "\(context.mcpTools) tools from servers" : nil,
            context.skills > 0 ? "\(context.skills) skills" : nil,
            context.commands > 0 ? "\(context.commands) commands" : nil,
        ].compactMap { $0 }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }
}

public enum ChangeKind: String, Sendable, CaseIterable {
    case added, untracked, deleted, renamed, modified

    public init(index: String, worktree: String) {
        let column = worktree.trimmingCharacters(in: .whitespaces).isEmpty ? index : worktree
        let c = column.trimmingCharacters(in: .whitespaces).first ?? "?"
        self = switch c {
        case "?": .untracked
        case "A", "C": .added
        case "D": .deleted
        case "R": .renamed
        default: .modified
        }
    }

    public var letter: String {
        switch self {
        case .added: "A"
        case .untracked: "U"
        case .deleted: "D"
        case .renamed: "R"
        case .modified: "M"
        }
    }

    public var word: String {
        switch self {
        case .added: "Added"
        case .untracked: "New, not yet tracked"
        case .deleted: "Deleted"
        case .renamed: "Renamed"
        case .modified: "Modified"
        }
    }
}

public struct ChangedFile: Hashable, Sendable, Identifiable {
    public let path: String
    public let kind: ChangeKind
    public let additions: Int
    public let deletions: Int
    public let oldPath: String?

    public var id: String { path }

    public init(path: String, kind: ChangeKind, additions: Int = 0, deletions: Int = 0, oldPath: String? = nil) {
        self.path = path
        self.kind = kind
        self.additions = additions
        self.deletions = deletions
        self.oldPath = oldPath
    }

    public var folder: String {
        guard let slash = path.lastIndex(of: "/") else { return "" }
        return String(path[...slash])
    }

    public var name: String { String(path.dropFirst(folder.count)) }
}

public struct GitChanges: Equatable, Sendable {
    public let isRepo: Bool
    public let branch: String?
    public let root: String?
    public let files: [ChangedFile]

    public init(isRepo: Bool, branch: String? = nil, root: String? = nil, files: [ChangedFile] = []) {
        self.isRepo = isRepo
        self.branch = branch
        self.root = root
        self.files = files
    }

    public init(status: GitStatusResult, stat: [GitDiffStat]) {
        let counts = Dictionary(stat.map { ($0.path, $0) }, uniquingKeysWith: { a, _ in a })
        self.init(isRepo: status.isRepo, branch: status.branch, root: status.root,
                  files: (status.files ?? []).map { f in
                      ChangedFile(path: f.path, kind: ChangeKind(index: f.index, worktree: f.worktree),
                                  additions: counts[f.path]?.additions ?? 0, deletions: counts[f.path]?.deletions ?? 0)
                  })
    }

    public var additions: Int { files.reduce(0) { $0 + $1.additions } }
    public var deletions: Int { files.reduce(0) { $0 + $1.deletions } }

    public var size: String { files.count == 1 ? "1 file" : "\(files.count) files" }
}

public enum FileShape: Sendable {
    case markdown, json, text

    public static func of(_ path: String) -> FileShape {
        let lower = path.lowercased()
        let name = lower.split(separator: "/").last.map(String.init) ?? lower
        if [".md", ".markdown", ".mdx"].contains(where: { name.hasSuffix($0) }) { return .markdown }
        if [".json", ".jsonl", ".ndjson", ".webmanifest"].contains(where: { name.hasSuffix($0) }) { return .json }
        if [".prettierrc", ".eslintrc", ".babelrc"].contains(where: { name.hasSuffix($0) }) { return .json }
        return .text
    }
}

public struct FileText: Equatable, Sendable {
    public var text: String?
    public var note: String?

    public init(text: String? = nil, note: String? = nil) {
        self.text = text
        self.note = note
    }

    public static let maxBytes = 262_144

    public init(_ read: FilesReadResult) {
        if !read.exists {
            self.init(note: "This file is not there any more.")
        } else if read.content.contains("\u{0}") {
            self.init(note: "Not text (\(read.size.formatted(.number.locale(Locale(identifier: "en_US")))) bytes).")
        } else {
            self.init(text: read.content,
                      note: read.truncated ? "Showing the first 256 KiB of \(read.size.formatted(.number.locale(Locale(identifier: "en_US")))) bytes." : nil)
        }
    }
}

/// The folder picker and Files both keep listings until a refresh or a change on the machine.
@MainActor @Observable
public final class FolderListings {
    public private(set) var children: [String: [FileEntry]] = [:]
    public private(set) var errors: [String: Error] = [:]
    private var requests: [String: UUID] = [:]

    public init() {}

    public func isLoading(_ path: String) -> Bool { requests[path] != nil }

    public func forget(where gone: (String) -> Bool) {
        children = children.filter { !gone($0.key) }
        errors = errors.filter { !gone($0.key) }
        requests = requests.filter { !gone($0.key) }
    }

    public func load(_ path: String, force: Bool = false, read: @escaping @MainActor () async throws -> [FileEntry]) async {
        guard !path.isEmpty, force || (children[path] == nil && !isLoading(path)) else { return }
        // A sheet may restart its view tasks. Finish the read unless a later refresh superseded it.
        let request = UUID()
        requests[path] = request
        let result = await Task { try await read() }.result
        guard requests[path] == request else { return }
        requests[path] = nil
        switch result {
        case .success(let entries):
            children[path] = entries.sorted { ($0.isDir ? 0 : 1, $0.name.lowercased()) < ($1.isDir ? 0 : 1, $1.name.lowercased()) }
            errors[path] = nil
        case .failure(let error):
            errors[path] = error
        }
    }
}

/// Which file changes the Files browser offers on a machine: the `files` scope, and the machine
/// answering the method (older agents have no files.rename).
public struct FileActionsAllowed: Equatable, Sendable {
    public var mkdir: Bool
    public var rename: Bool
    public var remove: Bool

    public init(scopes: Set<String>, capabilities: Set<String>) {
        let files = scopes.contains("files")
        mkdir = files && capabilities.contains("files.mkdir")
        rename = files && capabilities.contains("files.rename")
        remove = files && capabilities.contains("files.remove")
    }

    /// Whether removing or renaming path would pull a session's folder out from under it.
    public static func holdsSession(_ path: String, folders: [String]) -> Bool {
        var p = path
        while p.count > 1, p.hasSuffix("/") { p.removeLast() }
        return folders.contains { $0 == p || $0.hasPrefix(p + "/") }
    }
}

extension HostConnection {
    /// Create a single folder and use the path as the machine reports it.
    public func createFolder(_ path: String) async throws -> String {
        let result = try await call(HostMethods.filesMkdir, FilesMkdirParams(path: path, parents: false, allowOutsideHome: true))
        guard result.created else { throw RpcError(code: 409, message: "A folder with this name already exists.") }
        return result.path
    }
}

public enum PatchText {
    public static let maxBytes = 400_000

    public static func display(_ result: GitDiffResult) -> String {
        var text = result.diff ?? ""
        if text.hasSuffix("\n") { text.removeLast() }
        if result.truncated == true { text += "\n… the rest is too long to show" }
        return text
    }
}

/// What one commit changed, read with `git.diff { head: sha, stat: true }`.
public struct CommitChanges: Equatable, Sendable {
    public let files: [ChangedFile]
    /// Each file's diff, by path, unless the commit's diff was too long to read whole.
    public let diffs: [String: String]?

    public init(files: [ChangedFile], diffs: [String: String]?) {
        self.files = files
        self.diffs = diffs
    }

    public init(_ result: GitDiffResult) {
        let parts = CommitDiff.split(result.diff ?? "")
        let files = (result.files ?? []).map { f in
            ChangedFile(path: f.path, kind: f.oldPath != nil ? .renamed : parts[f.path]?.kind ?? .modified,
                        additions: f.additions, deletions: f.deletions, oldPath: f.oldPath)
        }
        self.init(files: files, diffs: result.truncated == true ? nil : parts.mapValues(\.text))
    }

    public var additions: Int { files.reduce(0) { $0 + $1.additions } }
    public var deletions: Int { files.reduce(0) { $0 + $1.deletions } }

    /// A file's diff when the whole commit was read; a rename read alone would look like a new file.
    public func known(_ file: ChangedFile) -> String? {
        if let diff = diffs?[file.path] { return diff }
        if let old = file.oldPath { return "Renamed from \(old). The commit is too long to show what changed in it." }
        return nil
    }
}

public enum CommitDiff {
    private static let stop = try! NSRegularExpression(pattern: "^(@@|Binary files|GIT binary patch)", options: .anchorsMatchLines)
    private static let hunk = try! NSRegularExpression(pattern: "^@@", options: .anchorsMatchLines)
    private static let plus = try! NSRegularExpression(pattern: "^\\+\\+\\+ (.*)$", options: .anchorsMatchLines)
    private static let renameTo = try! NSRegularExpression(pattern: "^rename to (.*)$", options: .anchorsMatchLines)
    private static let diffLine = try! NSRegularExpression(pattern: "^diff --git (.*)$", options: .anchorsMatchLines)
    private static let quotedB = try! NSRegularExpression(pattern: "\"b/(?:[^\"\\\\]|\\\\.)*\"$")
    private static let plainB = try! NSRegularExpression(pattern: " b/(.*)$")
    private static let pathHeader = try! NSRegularExpression(pattern: "^(diff --git|index |--- |\\+\\+\\+ )")

    private static func group(_ re: NSRegularExpression, _ s: String, _ n: Int = 1) -> String? {
        guard let m = re.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)), let r = Range(m.range(at: n), in: s) else { return nil }
        return String(s[r])
    }

    private static func offset(_ re: NSRegularExpression, _ s: String) -> String.Index? {
        re.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)).flatMap { Range($0.range, in: s)?.lowerBound }
    }

    private static func dropB(_ path: String) -> String { path.hasPrefix("b/") ? String(path.dropFirst(2)) : path }

    /// A whole diff cut into its files, each found by the path it has after the change.
    public static func split(_ diff: String) -> [String: (text: String, kind: ChangeKind)] {
        var out: [String: (text: String, kind: ChangeKind)] = [:]
        for chunk in chunks(diff) {
            let header = offset(stop, chunk).map { String(chunk[..<$0]) } ?? chunk
            let to: String?
            if let p = group(plus, header), p != "/dev/null" {
                to = dropB(unquote(p))
            } else if let renamed = group(renameTo, header) {
                to = unquote(renamed)
            } else {
                let line = group(diffLine, header) ?? ""
                to = group(quotedB, line, 0).map { dropB(unquote($0)) } ?? group(plainB, line)
            }
            guard let to else { continue }
            let kind: ChangeKind = header.contains(lineStarting: "new file mode") ? .added
                : header.contains(lineStarting: "deleted file mode") ? .deleted
                : header.contains(lineStarting: "rename from") ? .renamed : .modified
            out[to] = (body(chunk), kind)
        }
        return out
    }

    private static func chunks(_ diff: String) -> [String] {
        var out: [String] = []
        var current: [Substring] = []
        for line in diff.split(separator: "\n", omittingEmptySubsequences: false) {
            if line.hasPrefix("diff --git ") {
                if !current.isEmpty { out.append(current.joined(separator: "\n")) }
                current = [line]
            } else if !current.isEmpty {
                current.append(line)
            }
        }
        if !current.isEmpty { out.append(current.joined(separator: "\n")) }
        return out
    }

    /// A file's part of a diff: what its header says beyond the paths, then its hunks.
    public static func body(_ chunk: String) -> String {
        let at = offset(hunk, chunk)
        let head = String(chunk[..<(at ?? chunk.endIndex)]).components(separatedBy: "\n")
            .filter { !$0.isEmpty && pathHeader.firstMatch(in: $0, range: NSRange($0.startIndex..., in: $0)) == nil }
        var hunks: [String] = []
        if let at {
            var rest = String(chunk[at...])
            if rest.hasSuffix("\n") { rest.removeLast() }
            hunks = [rest]
        }
        return (head + hunks).joined(separator: "\n")
    }

    /// One file read alone from a commit.
    public static func file(_ result: GitDiffResult) -> String {
        body(result.diff ?? "") + (result.truncated == true ? "\n… the rest is too long to show" : "")
    }

    /// A path as git writes it in a diff header: C-quoted when it holds odd characters.
    public static func unquote(_ raw: String) -> String {
        let p = raw.hasSuffix("\t") ? String(raw.dropLast()) : raw
        guard p.hasPrefix("\""), p.count >= 2 else { return p }
        let chars = Array(p.unicodeScalars.dropFirst().dropLast())
        let escapes: [Unicode.Scalar: UInt8] = ["n": 10, "t": 9, "r": 13, "\"": 34, "\\": 92, "a": 7, "b": 8, "f": 12, "v": 11]
        var bytes: [UInt8] = []
        var i = 0
        while i < chars.count {
            let ch = chars[i]
            guard ch == "\\", i + 1 < chars.count else {
                bytes += Array(String(ch).utf8)
                i += 1
                continue
            }
            let octal = chars[(i + 1)...].prefix(3)
            if octal.count == 3, octal.allSatisfy({ ("0"..."7").contains($0) }), let v = UInt8(String(String.UnicodeScalarView(octal)), radix: 8) {
                bytes.append(v)
                i += 4
            } else {
                let next = chars[i + 1]
                bytes += escapes[next].map { [$0] } ?? Array(String(next).utf8)
                i += 2
            }
        }
        return String(decoding: bytes, as: UTF8.self)
    }
}

private extension String {
    func contains(lineStarting prefix: String) -> Bool {
        hasPrefix(prefix) || contains("\n" + prefix)
    }
}

public enum PathText {
    // The host can be Windows even though the picker runs on iOS. Never go above a drive or share.
    private static func windowsRoot(_ path: String) -> String? {
        guard let range = path.range(of: #"^(?:[A-Za-z]:[\\/]|(?:\\\\|//)[^\\/]+[\\/][^\\/]+)"#, options: .regularExpression) else { return nil }
        return String(path[range])
    }

    public static func isAbsolute(_ path: String) -> Bool {
        path.hasPrefix("/") || windowsRoot(path) != nil
    }

    public static func tilde(_ path: String, home: String?) -> String {
        guard let home, !home.isEmpty else { return path }
        let h = home.hasSuffix("/") && home.count > 1 ? String(home.dropLast()) : home
        if path == h { return "~" }
        if path.hasPrefix(h + "/") { return "~" + path.dropFirst(h.count) }
        return path
    }

    public static func parent(_ path: String) -> String {
        if let root = windowsRoot(path) {
            let components = path.dropFirst(root.count).split { $0 == "\\" || $0 == "/" }
            guard components.count > 1, let parent = components.dropLast().last else { return root }
            return String(path[..<parent.endIndex])
        }
        let trimmed = path.count > 1 && path.hasSuffix("/") ? String(path.dropLast()) : path
        guard let slash = trimmed.lastIndex(of: "/"), slash != trimmed.startIndex else { return "/" }
        return String(trimmed[..<slash])
    }

    public static func join(_ folder: String, _ relative: String) -> String {
        if windowsRoot(folder) != nil {
            let base = folder.replacingOccurrences(of: "/", with: "\\")
            return base + (base.hasSuffix("\\") ? "" : "\\") + relative.replacingOccurrences(of: "/", with: "\\")
        }
        let base = folder.count > 1 && folder.hasSuffix("/") ? String(folder.dropLast()) : folder
        return base == "/" ? "/" + relative : base + "/" + relative
    }

    public static func isFolderName(_ name: String) -> Bool {
        !name.isEmpty && name != "." && name != ".." && !name.contains("/") && !name.contains("\\")
    }

    public static func contains(_ folder: String, _ path: String) -> Bool {
        let base = folder.count > 1 && folder.hasSuffix("/") ? String(folder.dropLast()) : folder
        return path == base || path.hasPrefix(base == "/" ? "/" : base + "/")
    }
}

public enum ToolServerState {
    public enum Tone: Sendable { case success, info, warning, danger, faint, muted }

    public static func label(_ server: SessionMcpServer) -> String {
        switch server.status {
        case "connected": server.tools == 1 ? "1 tool" : "\(server.tools) tools"
        case "configured": "Configured"
        case "connecting": "Connecting"
        case "needs_auth": "Needs sign-in"
        case "failed": "Failed"
        case "disabled": "Off"
        default: server.status
        }
    }

    public static func tone(_ status: String) -> Tone {
        switch status {
        case "connected": .success
        case "connecting": .info
        case "needs_auth": .warning
        case "failed": .danger
        case "disabled": .faint
        default: .muted
        }
    }

    public static func signable(_ status: String) -> Bool { status == "needs_auth" || status == "failed" }

    public static func aside(_ servers: [SessionMcpServer]) -> String? {
        guard !servers.isEmpty else { return nil }
        return "\(servers.filter { $0.status == "connected" }.count) of \(servers.count) connected"
    }
}
