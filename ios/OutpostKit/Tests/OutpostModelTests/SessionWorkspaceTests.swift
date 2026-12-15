import Foundation
import Testing
@testable import OutpostModel

struct SessionWorkspaceTests {
    let defaults = UserDefaults(suiteName: UUID().uuidString)!

    @Test func eachAccountAndMachineKeepsItsOwnWorkspace() {
        let mine = SessionWorkspaces(account: "u", defaults: defaults)
        let theirs = SessionWorkspaces(account: "v", defaults: defaults)
        mine.remember(SessionWorkspace(origin: .folder, folder: "/src/a", worktree: true, groupId: "grp_a"), for: "h1")
        mine.remember(SessionWorkspace(origin: .github, repo: "o/r", base: "main"), for: "h2")
        #expect(mine.lastMachine == "h2")
        #expect(mine.workspace(for: "h1")?.folder == "/src/a")
        #expect(mine.workspace(for: "h1")?.worktree == true)
        #expect(mine.workspace(for: "h2")?.base == "main")
        #expect(theirs.lastMachine == nil)
        #expect(theirs.workspace(for: "h1") == nil)
    }

    @Test func anInvalidWorkspaceIsNotOffered() {
        let store = SessionWorkspaces(account: "u", defaults: defaults)
        store.remember(SessionWorkspace(origin: .folder, folder: "relative"), for: "h")
        #expect(store.workspace(for: "h") == nil)
        store.remember(SessionWorkspace(origin: .github, repo: ""), for: "h")
        #expect(store.workspace(for: "h") == nil)
    }

    @Test func aWindowsFolderCanBeUsedAgain() {
        let store = SessionWorkspaces(account: "u", defaults: defaults)
        store.remember(SessionWorkspace(origin: .folder, folder: "C:\\src\\New project"), for: "h")
        #expect(store.workspace(for: "h")?.folder == "C:\\src\\New project")
        #expect(!SessionWorkspace(origin: .folder, folder: "C:project").valid)
    }

    @Test func aGoneGroupFallsBackToNone() {
        let workspace = SessionWorkspace(origin: .folder, folder: "/a", groupId: "grp_gone")
        #expect(workspace.group(in: ["grp_a"]) == nil)
        #expect(SessionWorkspace(origin: .folder, folder: "/a", groupId: "grp_a").group(in: ["grp_a"]) == "grp_a")
    }
}
