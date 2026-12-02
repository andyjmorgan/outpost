import Foundation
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

    public var id: String { path }

    public init(path: String, kind: ChangeKind, additions: Int = 0, deletions: Int = 0) {
        self.path = path
        self.kind = kind
        self.additions = additions
        self.deletions = deletions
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

public enum PatchText {
    public static let maxBytes = 400_000

    public static func display(_ result: GitDiffResult) -> String {
        var text = result.diff ?? ""
        if text.hasSuffix("\n") { text.removeLast() }
        if result.truncated == true { text += "\n… the rest is too long to show" }
        return text
    }
}

public enum PathText {
    public static func tilde(_ path: String, home: String?) -> String {
        guard let home, !home.isEmpty else { return path }
        let h = home.hasSuffix("/") && home.count > 1 ? String(home.dropLast()) : home
        if path == h { return "~" }
        if path.hasPrefix(h + "/") { return "~" + path.dropFirst(h.count) }
        return path
    }

    public static func parent(_ path: String) -> String {
        let trimmed = path.count > 1 && path.hasSuffix("/") ? String(path.dropLast()) : path
        guard let slash = trimmed.lastIndex(of: "/"), slash != trimmed.startIndex else { return "/" }
        return String(trimmed[..<slash])
    }

    public static func join(_ folder: String, _ relative: String) -> String {
        let base = folder.count > 1 && folder.hasSuffix("/") ? String(folder.dropLast()) : folder
        return base == "/" ? "/" + relative : base + "/" + relative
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
