import Foundation
import Testing
@testable import OutpostModel
import OutpostTransport

struct SessionPanesTests {
    @Test func fileActionsNeedTheScopeAndTheMethod() {
        let all: Set<String> = ["files.mkdir", "files.rename", "files.remove"]
        #expect(FileActionsAllowed(scopes: ["view", "files"], capabilities: all) == .init(scopes: ["files"], capabilities: all))
        let allowed = FileActionsAllowed(scopes: ["view", "files"], capabilities: all)
        #expect(allowed.mkdir && allowed.rename && allowed.remove)
        let viewOnly = FileActionsAllowed(scopes: ["view"], capabilities: all)
        #expect(!viewOnly.mkdir && !viewOnly.rename && !viewOnly.remove)
        // An agent from before files.rename.
        let older = FileActionsAllowed(scopes: ["view", "files"], capabilities: ["files.remove"])
        #expect(!older.mkdir && !older.rename && older.remove)
    }

    @Test func createsOneFolderAndReportsDuplicates() async throws {
        let machine = FolderMachine()
        let path = try await machine.createFolder("/work/./New project")
        #expect(path == "/work/New project")
        await #expect(throws: RpcError(code: 409, message: "A folder with this name already exists.")) {
            try await machine.createFolder("/work/./New project")
        }
    }

    @Test func aFolderNameIsOneComponent() {
        for name in ["", ".", "..", "a/b", "a\\b", "../work", "/work"] {
            #expect(!PathText.isFolderName(name))
        }
        #expect(PathText.isFolderName("New project"))
        #expect(PathText.isFolderName(".hidden"))
    }

    @Test @MainActor func aLateListingCannotHideANewFolder() async {
        let listings = FolderListings()
        let gate = AsyncStream<Void>.makeStream()
        let first = Task {
            await listings.load("/work") {
                for await _ in gate.stream {}
                return []
            }
        }
        while !listings.isLoading("/work") { await Task.yield() }
        let folder = FileEntry(name: "app", path: "/work/app", isDir: true, isSymlink: false, size: 0, mtime: "")
        await listings.load("/work", force: true) { [folder] }
        gate.continuation.finish()
        await first.value
        #expect(listings.children["/work"] == [folder])
        #expect(!listings.isLoading("/work"))
    }

    @Test func aSessionFolderIsHeld() {
        let folders = ["/Users/me/src/app"]
        #expect(FileActionsAllowed.holdsSession("/Users/me/src/app", folders: folders))
        #expect(FileActionsAllowed.holdsSession("/Users/me/src/", folders: folders))
        #expect(!FileActionsAllowed.holdsSession("/Users/me/src/app/lib", folders: folders))
        #expect(!FileActionsAllowed.holdsSession("/Users/me/src/ap", folders: folders))
    }

    @Test(arguments: [
        (700, "700"), (999, "999"), (1000, "1.0k"), (5500, "5.5k"), (30_000, "30.0k"), (99_950, "100.0k"),
        (100_000, "100k"), (167_000, "167k"), (200_000, "200k"), (1_200_000, "1.2M"), (12_000_000, "12M"),
    ])
    func shortCounts(_ n: Int, _ text: String) {
        #expect(TokenCount.short(n) == text)
    }

    @Test func contextAside() {
        #expect(TokenCount.contextAside(used: 30_000, window: 200_000) == "30.0k of 200k · 15%")
        #expect(TokenCount.contextAside(used: 30_000, window: 0) == "30.0k of 0")
        #expect(TokenCount.percent(used: 300, window: 200) == 100)
    }

    @Test func inOutCountsCacheAsInput() {
        let usage = SessionUsage(input: 1000, output: 900, cacheRead: 10_000, cacheWrite: 1000, reasoning: 0)
        #expect(TokenCount.inOut(usage) == "12.0k in · 900 out")
    }

    @Test func extras() {
        let c = SessionContext(used: 1, window: 2, parts: [], memoryFiles: [], mcpTools: 12, skills: 0, commands: 3)
        #expect(TokenCount.extras(c) == "12 tools from servers · 3 commands")
        let none = SessionContext(used: 1, window: 2, parts: [], memoryFiles: [], mcpTools: 0, skills: 0, commands: 0)
        #expect(TokenCount.extras(none) == nil)
    }

    @Test(arguments: [
        ("?", "?", ChangeKind.untracked), ("M", " ", .modified), (" ", "M", .modified), ("A", " ", .added),
        ("C", " ", .added), ("D", " ", .deleted), (" ", "D", .deleted), ("R", " ", .renamed), ("A", "M", .modified),
        (" ", " ", .untracked), ("U", "U", .modified),
    ])
    func changeKinds(_ index: String, _ worktree: String, _ kind: ChangeKind) {
        #expect(ChangeKind(index: index, worktree: worktree) == kind)
    }

    @Test func changesKeepStatusOrderAndCounts() {
        let status = GitStatusResult(isRepo: true, root: "/r", branch: "main", files: [
            GitFile(path: "b.txt", index: "?", worktree: "?"),
            GitFile(path: "src/a.swift", index: " ", worktree: "M"),
        ])
        let changes = GitChanges(status: status, stat: [GitDiffStat(path: "src/a.swift", additions: 2, deletions: 1)])
        #expect(changes.files.map(\.path) == ["b.txt", "src/a.swift"])
        #expect(changes.files[0].kind == .untracked)
        #expect(changes.additions == 2 && changes.deletions == 1)
        #expect(changes.size == "2 files")
        #expect(changes.files[1].folder == "src/" && changes.files[1].name == "a.swift")
        #expect(changes.files[0].folder == "")
    }

    @Test(arguments: [
        ("README.md", FileShape.markdown), ("docs/a.MDX", .markdown), ("package.json", .json), ("log.jsonl", .json),
        ("x.ndjson", .json), (".prettierrc", .json), ("app.webmanifest", .json), ("main.ts", .text), ("Makefile", .text),
    ])
    func fileShapes(_ path: String, _ shape: FileShape) {
        #expect(FileShape.of(path) == shape)
    }

    @Test func fileNotes() {
        let gone = FilesReadResult(path: "/a", exists: false, content: "", encoding: "utf8", size: 0, truncated: false)
        #expect(FileText(gone) == FileText(note: "This file is not there any more."))
        let binary = FilesReadResult(path: "/a", exists: true, content: "a\u{0}b", encoding: "utf8", size: 11_226, truncated: false)
        #expect(FileText(binary).note == "Not text (11,226 bytes).")
        #expect(FileText(binary).text == nil)
        let long = FilesReadResult(path: "/a", exists: true, content: "abc", encoding: "utf8", size: 300_000, truncated: true)
        #expect(FileText(long) == FileText(text: "abc", note: "Showing the first 256 KiB of 300,000 bytes."))
    }

    @Test func patchText() {
        #expect(PatchText.display(GitDiffResult(isRepo: true, diff: "@@ a\n+b\n")) == "@@ a\n+b")
        #expect(PatchText.display(GitDiffResult(isRepo: true, diff: "+b\n", truncated: true)) == "+b\n… the rest is too long to show")
    }

    @Test func paths() {
        #expect(PathText.tilde("/Users/me/src", home: "/Users/me") == "~/src")
        #expect(PathText.tilde("/Users/me", home: "/Users/me/") == "~")
        #expect(PathText.tilde("/Users/meta", home: "/Users/me") == "/Users/meta")
        #expect(PathText.parent("/a/b/") == "/a")
        #expect(PathText.parent("/a") == "/")
        #expect(PathText.isAbsolute("/a") && !PathText.isAbsolute("a"))
        #expect(PathText.isAbsolute("C:\\src") && !PathText.isAbsolute("C:src"))
        #expect(PathText.parent("C:\\src") == "C:\\")
        #expect(PathText.parent("C:\\") == "C:\\")
        #expect(PathText.parent("D:/src/app/") == "D:/src")
        #expect(PathText.isAbsolute("\\\\build\\projects"))
        #expect(PathText.parent("\\\\build\\projects\\app") == "\\\\build\\projects")
        #expect(PathText.parent("\\\\build\\projects") == "\\\\build\\projects")
        #expect(PathText.join("/", "x") == "/x")
        #expect(PathText.join("/r/", "x/y") == "/r/x/y")
        #expect(PathText.join("C:\\", "app") == "C:\\app")
        #expect(PathText.join("D:/src/app/", "docs") == "D:\\src\\app\\docs")
        #expect(PathText.join("\\\\build\\projects", "app") == "\\\\build\\projects\\app")
        #expect(PathText.contains("/r", "/r/x") && PathText.contains("/", "/x") && !PathText.contains("/r", "/rx"))
    }

    @Test func toolServers() {
        let servers = [
            SessionMcpServer(name: "github", status: "connected", tools: 1),
            SessionMcpServer(name: "drive", status: "needs_auth", tools: 0),
        ]
        #expect(ToolServerState.label(servers[0]) == "1 tool")
        #expect(ToolServerState.label(servers[1]) == "Needs sign-in")
        #expect(ToolServerState.label(SessionMcpServer(name: "x", status: "weird", tools: 0)) == "weird")
        #expect(ToolServerState.aside(servers) == "1 of 2 connected")
        #expect(ToolServerState.aside([]) == nil)
    }
}

private actor FolderMachine: HostConnection {
    let hostId = "h"
    private var exists = false

    func call(_ method: String, _ params: JSONValue?, timeout: Duration) async throws -> JSONValue {
        #expect(method == "files.mkdir")
        #expect(params == ["path": "/work/./New project", "parents": false, "allowOutsideHome": true])
        defer { exists = true }
        return ["path": "/work/New project", "created": .bool(!exists)]
    }

    func notifications(_ method: String) async -> AsyncStream<JSONValue> { AsyncStream { $0.finish() } }
    func notify(_ method: String, _ params: JSONValue?) async {}
    func close() async {}
    func waitForClose() async -> CloseReason { .known(.localClose) }
    var closeReason: CloseReason? { nil }
}
