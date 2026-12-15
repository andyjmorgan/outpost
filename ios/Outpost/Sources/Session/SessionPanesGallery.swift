import OutpostModel
import OutpostTransport
import SwiftUI

struct SessionPanesGallery: View {
    @State private var sheet: Sheet?
    @Environment(\.op) private var c

    enum Sheet: String, Identifiable {
        case files, markdown, json, text, newFolder, rename, delete, deleteFolder
        var id: String { rawValue }
    }

    @State private var paneOpen = true
    @State private var paneTab: SideTab = .details
    @State private var paneWidth = SidePaneSize.standard

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            label("side pane · tap tabs, fold, drag the edge")
            framed {
                HStack(spacing: 0) {
                    Color.clear.frame(maxWidth: .infinity)
                    SidePane(tabs: SideTab.allCases, badges: [.changes: Self.changes.files.count, .agents: 2, .jobs: 1], tab: paneTab,
                             open: $paneOpen, width: $paneWidth, row: 760, select: { paneTab = $0; paneOpen = true }) { tab in
                        switch tab {
                        case .details: ScrollView { DetailsBody(details: Self.claude, phase: .shown, workspace: Self.workspace) }
                        case .changes: ScrollView { ChangesList(changes: Self.changes, diff: Self.diff, read: Self.read) }
                        case .files: FilesSheet(start: "/Users/me/src/outpost", home: "/Users/me", list: Self.list, read: Self.read,
                                                inline: true, ops: Self.ops)
                        case .agents: Text("No sub-agents in this session.").opFont(.footnote).foregroundStyle(c.mutedForeground)
                        case .jobs: Text("Nothing is running in the background.").opFont(.footnote).foregroundStyle(c.mutedForeground)
                        case .terminal: TerminalEnded {}
                        }
                    }
                }
                .frame(height: 420)
            }
            label("details · claude code")
            framed { DetailsBody(details: Self.claude, phase: .shown, workspace: Self.workspace, canSignIn: true) }
            label("details · tool server sign-in open")
            framed {
                DetailsBody(details: Self.claude, phase: .shown, workspace: [], canSignIn: true,
                            signIns: ["drive": .waiting(url: "https://example.com/sign-in", since: .now),
                                      "linear": .error("The sign-in did not start.")])
            }
            label("details · codex, totals only")
            framed { DetailsBody(details: Self.codex, phase: .shown, workspace: Self.workspace) }
            label("details · not running")
            framed { DetailsBody(details: Self.dormant, phase: .shown, workspace: []) }
            label("details · asking, waiting, failed")
            framed {
                VStack(spacing: 0) {
                    DetailsBody(details: nil, phase: .asking, workspace: [])
                    DetailsBody(details: nil, phase: .waiting, workspace: [])
                    DetailsBody(details: nil, phase: .failed, workspace: [])
                }
            }

            label("changes · header size")
            HStack(spacing: 8) {
                Text("Changes").opFont(.bodyStrong).foregroundStyle(c.foreground)
                ChangeSize(files: Self.changes.files.count, additions: Self.changes.additions, deletions: Self.changes.deletions)
            }
            label("changes · list, tap a row")
            framed { ChangesList(changes: Self.changes, diff: Self.diff, read: Self.read) }
            label("changes · opened diff")
            framed { ChangeRow(file: Self.changes.files[0], stamp: 0, diff: Self.diff, read: Self.read, open: true) }
            label("changes · untracked, opened on its file")
            framed { ChangeRow(file: Self.changes.files[3], stamp: 0, diff: { _ in "" }, read: Self.read, open: true) }
            label("changes · binary, nothing to show")
            framed { ChangeRow(file: Self.changes.files[5], stamp: 0, diff: { _ in "" }, read: nil, open: true) }
            label("changes · clean")
            framed { ChangesList(changes: GitChanges(isRepo: true, branch: "main", files: []), diff: Self.diff) }

            label("file view · markdown, json, jsonl, text, empty")
            framed { FileContent(path: "README.md", text: Self.markdown, source: false).frame(height: 220) }
            framed { FileContent(path: "package.json", text: Self.json, source: false).frame(height: 220) }
            framed { FileContent(path: "events.jsonl", text: Self.jsonl, source: false).frame(height: 160) }
            framed { FileContent(path: "main.ts", text: Self.text, source: false).frame(height: 140) }
            framed { FileContent(path: "empty.txt", text: "", source: false).frame(height: 60) }
            label("files · sheets")
            HStack(spacing: 8) {
                Button("Files") { sheet = .files }.opStyle(.outline, size: .small)
                Button("New folder") { sheet = .newFolder }.opStyle(.outline, size: .small)
                Button("Markdown") { sheet = .markdown }.opStyle(.outline, size: .small)
                Button("JSON") { sheet = .json }.opStyle(.outline, size: .small)
                Button("Binary") { sheet = .text }.opStyle(.outline, size: .small)
            }
            label("files · rename and delete (long-press a row in Files for the menu)")
            HStack(spacing: 8) {
                Button("Rename") { sheet = .rename }.opStyle(.outline, size: .small)
                Button("Delete file") { sheet = .delete }.opStyle(.outline, size: .small)
                Button("Delete session folder") { sheet = .deleteFolder }.opStyle(.outline, size: .small)
            }
        }
        .sheet(item: $sheet) { which in
            switch which {
            case .files:
                FilesSheet(start: "/Users/me/src/outpost", home: "/Users/me", list: Self.list, read: Self.read, ops: Self.ops)
            case .newFolder:
                FileNameSheet(action: .newFolder("/Users/me/src/outpost")) { name in
                    if name == "src" { throw RpcError(code: 409, message: "A folder with this name already exists.") }
                }
            case .rename:
                FileNameSheet(action: .rename(FileTarget(path: "/Users/me/src/outpost/notes.md", name: "notes.md", isDir: false))) { name in
                    if name == "README.md" { throw RpcError(code: 409, message: "already exists: /Users/me/src/outpost/README.md") }
                }
            case .delete:
                FileDeleteSheet(target: FileTarget(path: "/Users/me/src/outpost/notes.md", name: "notes.md", isDir: false),
                                holdsSession: false) {}
            case .deleteFolder:
                FileDeleteSheet(target: FileTarget(path: "/Users/me/src/outpost", name: "outpost", isDir: true),
                                holdsSession: true) { throw RpcError(code: 500, message: "permission denied: /Users/me/src/outpost") }
            case .markdown: fileSheet("/Users/me/src/outpost/README.md")
            case .json: fileSheet("/Users/me/src/outpost/package.json")
            case .text: fileSheet("/Users/me/src/outpost/logo.png")
            }
        }
    }

    private func fileSheet(_ path: String) -> some View {
        NavigationStack { FileScreen(path: path, home: "/Users/me", read: Self.read) }
    }

    private func label(_ text: String) -> some View {
        GalleryLabel(text)
    }

    private func framed<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        content()
            .background(c.background)
            .opBorder(c.border, radius: OPRadius.md)
            .clipShape(RoundedRectangle(cornerRadius: OPRadius.md))
    }

    static let workspace = [("Machine", "studio"), ("Path", "/Users/me/src/outpost"), ("Branch", "claude/ios-panes")]

    static let claude = SessionDetails(
        fetchedAt: "2026-12-01T00:00:00Z",
        context: SessionContext(used: 30_000, window: 200_000, autoCompactAt: 167_000, parts: [
            .init(name: "System prompt", tokens: 3_100, kind: "used"),
            .init(name: "System tools", tokens: 11_800, kind: "used"),
            .init(name: "Memory files", tokens: 1_400, kind: "used"),
            .init(name: "Messages", tokens: 13_700, kind: "used"),
            .init(name: "Autocompact buffer", tokens: 33_000, kind: "reserved"),
            .init(name: "MCP tools", tokens: 5_500, kind: "deferred"),
        ], memoryFiles: [
            .init(path: "~/.claude/CLAUDE.md", tokens: 900),
            .init(path: "/Users/me/src/outpost/AGENTS.md", tokens: 500),
        ], mcpTools: 12, skills: 4, commands: 0),
        mcpServers: [
            SessionMcpServer(name: "github", status: "connected", tools: 9),
            SessionMcpServer(name: "linear", status: "connected", tools: 1),
            SessionMcpServer(name: "drive", status: "needs_auth", tools: 0, signIn: true),
            SessionMcpServer(name: "datadog", status: "failed", tools: 0, error: "Connection refused: 127.0.0.1:43118", signIn: true),
            SessionMcpServer(name: "local", status: "connecting", tools: 0),
            SessionMcpServer(name: "old", status: "disabled", tools: 0),
        ],
        total: SessionUsage(input: 4_200, output: 18_400, cacheRead: 410_000, cacheWrite: 32_000, reasoning: 0),
        lastTurn: SessionUsage(input: 300, output: 1_900, cacheRead: 29_000, cacheWrite: 700, reasoning: 0))

    static let codex = SessionDetails(
        fetchedAt: "2026-12-01T00:00:00Z",
        context: SessionContext(used: 52_300, window: 272_000, parts: [], memoryFiles: [], mcpTools: 0, skills: 0, commands: 0),
        mcpServers: [],
        total: SessionUsage(input: 120_000, output: 9_400, cacheRead: 0, cacheWrite: 0, reasoning: 2_000))

    static let dormant = SessionDetails(fetchedAt: "2026-12-01T00:00:00Z", mcpServers: [], dormant: true)

    static let changes = GitChanges(isRepo: true, branch: "main", root: "/Users/me/src/outpost", files: [
        ChangedFile(path: "ios/Outpost/Sources/Session/SessionScreen.swift", kind: .modified, additions: 42, deletions: 3),
        ChangedFile(path: "ios/Outpost/Sources/Session/ChangesPane.swift", kind: .added, additions: 180),
        ChangedFile(path: "web/src/session/old-panel.tsx", kind: .deleted, deletions: 61),
        ChangedFile(path: "docs/notes/a-rather-long-file-name-for-truncation.md", kind: .untracked),
        ChangedFile(path: "README.md", kind: .renamed),
        ChangedFile(path: "assets/logo.png", kind: .modified),
    ])

    static let patch = """
        diff --git a/ios/Outpost/Sources/Session/SessionScreen.swift b/ios/Outpost/Sources/Session/SessionScreen.swift
        index 1a2b3c4..5d6e7f8 100644
        --- a/ios/Outpost/Sources/Session/SessionScreen.swift
        +++ b/ios/Outpost/Sources/Session/SessionScreen.swift
        @@ -40,7 +40,12 @@ private struct SessionContent: View {
             private var sessionMenu: some View {
                 Menu {
        -            Button(quiet ? "Show every step" : "Fold the steps") {
        +            Section {
        +                Button("Details", systemImage: "gauge") { pane = .details }
        +                Button("Changes", systemImage: "plus.forwardslash.minus") { pane = .changes }
        +                Button("Files", systemImage: "folder") { pane = .files }
        +            }
        +            Button(quiet ? "Show every step" : "Fold the steps") {
                     let next = !quiet
        """

    static let markdown = """
        # Outpost

        Run **Claude Code** or Codex on your own machine and steer it from a phone.

        - End-to-end encrypted
        - `outpost-host` connects outward to the relay

        ```sh
        make install
        ```
        """

    static let json = """
        {"name": "outpost-web", "private": true, "version": "0.1.6", "scripts": {"dev": "vite", "build": "tsc && vite build"},
         "dependencies": {"react": "^19.0.0", "lucide-react": "^0.400.0"}, "engines": null, "workspaces": []}
        """

    static let jsonl = """
        {"type": "turn.started", "at": 1}
        {"type": "item.completed", "ok": true}
        """

    static let text = """
        export function k(n: number): string {
          return n >= 1000 ? `${(n / 1000).toFixed(1)}k` : String(n)  // a long line that keeps going to show horizontal scrolling
        }
        """

    static func diff(_ path: String) async -> String { patch }

    /// Rename and delete that succeed without a machine (the tree does not change).
    static let ops = FileOps(createFolder: { $0 }, rename: { _, _ in }, remove: { _, _ in }, sessionFolders: ["/Users/me/src/outpost"])

    static func read(_ path: String) async -> FileText {
        if path.hasSuffix(".png") { return FileText(note: "Not text (11,226 bytes).") }
        if path.hasSuffix(".json") { return FileText(text: json) }
        if path.hasSuffix(".md") { return FileText(text: markdown) }
        return FileText(text: text, note: "Showing the first 256 KiB of 300,000 bytes.")
    }

    static func list(_ path: String) async throws -> [FileEntry] {
        func entry(_ name: String, dir: Bool) -> FileEntry {
            FileEntry(name: name, path: PathText.join(path, name), isDir: dir, isSymlink: false, size: 0, mtime: "")
        }
        if path.hasSuffix("/docs") { throw RpcError(code: -32000, message: "Permission denied") }
        if path.hasSuffix("/web") { return [] }
        return [entry(".github", dir: true), entry("docs", dir: true), entry("ios", dir: true), entry("web", dir: true),
                entry(".gitignore", dir: false), entry("README.md", dir: false), entry("package.json", dir: false),
                entry("logo.png", dir: false)]
    }
}
