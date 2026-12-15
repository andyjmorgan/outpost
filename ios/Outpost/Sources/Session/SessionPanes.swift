import Foundation
import Observation
import OutpostModel
import OutpostTransport

@MainActor @Observable
final class SessionPanes {
    enum Pane: String, Identifiable {
        case details, files, changes
        var id: String { rawValue }
    }

    let sessionId: String
    private(set) var git: GitChanges?
    private(set) var gitStamp = 0

    @ObservationIgnored private let channel: @MainActor () async throws -> HostConnection
    @ObservationIgnored private var gitRead: Task<Void, Never>?

    init(sessionId: String, channel: @escaping @MainActor () async throws -> HostConnection) {
        self.sessionId = sessionId
        self.channel = channel
    }

    func refreshGit(cwd: String, after delay: Duration = .milliseconds(600)) {
        gitRead?.cancel()
        gitRead = Task { [weak self] in
            try? await Task.sleep(for: delay)
            guard !Task.isCancelled, let self else { return }
            guard let changes = try? await self.readGit(cwd: cwd), !Task.isCancelled else { return }
            if changes != self.git { self.git = changes }
            self.gitStamp += 1
        }
    }

    func stop() {
        gitRead?.cancel()
    }

    private func readGit(cwd: String) async throws -> GitChanges {
        let conn = try await channel()
        let status = try await conn.call(HostMethods.gitStatus, GitCwdParams(cwd: cwd, allowOutsideHome: true))
        guard status.isRepo else { return GitChanges(isRepo: false) }
        let stat = try? await conn.call(HostMethods.gitDiff, GitDiffParams(cwd: cwd, maxBytes: 1, base: "HEAD", stat: true,
                                                                            allowOutsideHome: true))
        return GitChanges(status: status, stat: stat?.files ?? [])
    }

    func diff(cwd: String, path: String) async -> String {
        do {
            let conn = try await channel()
            let result = try await conn.call(HostMethods.gitDiff, GitDiffParams(cwd: cwd, path: path, maxBytes: PatchText.maxBytes,
                                                                                base: "HEAD", allowOutsideHome: true))
            return PatchText.display(result)
        } catch {
            return SessionScreenModel.describe(error)
        }
    }

    func commit(cwd: String, sha: String) async -> CommitChanges? {
        guard let conn = try? await channel(),
              let result = try? await conn.call(HostMethods.gitDiff, GitDiffParams(cwd: cwd, maxBytes: PatchText.maxBytes, head: sha,
                                                                                   stat: true, allowOutsideHome: true)),
              result.isRepo else { return nil }
        return CommitChanges(result)
    }

    func commitDiff(cwd: String, sha: String, path: String) async -> String {
        do {
            let conn = try await channel()
            let result = try await conn.call(HostMethods.gitDiff, GitDiffParams(cwd: cwd, path: path, maxBytes: PatchText.maxBytes,
                                                                                head: sha, allowOutsideHome: true))
            return CommitDiff.file(result)
        } catch {
            return SessionScreenModel.describe(error)
        }
    }

    func read(_ path: String) async -> FileText {
        do {
            let conn = try await channel()
            let result = try await conn.call(HostMethods.filesRead, FilesReadParams(path: path, maxBytes: FileText.maxBytes,
                                                                                    allowOutsideHome: true))
            return FileText(result)
        } catch {
            return FileText(note: SessionScreenModel.describe(error))
        }
    }

    func list(_ path: String) async throws -> [FileEntry] {
        let conn = try await channel()
        return try await conn.call(HostMethods.filesList, FilesListParams(path: path, includeDotNames: true, allowOutsideHome: true)).entries
    }

    func createFolder(_ path: String) async throws -> String {
        try await channel().createFolder(path)
    }

    func rename(_ path: String, to name: String) async throws {
        let conn = try await channel()
        _ = try await conn.call(HostMethods.filesRename, FilesRenameParams(path: path, name: name, allowOutsideHome: true))
    }

    func remove(_ path: String, recursive: Bool) async throws {
        let conn = try await channel()
        _ = try await conn.call(HostMethods.filesRemove, FilesRemoveParams(path: path, recursive: recursive, allowOutsideHome: true))
    }

    func inspect(ifRunning: Bool) async throws -> SessionDetails {
        let conn = try await channel()
        return try await conn.call(HostMethods.sessionInspect, SessionInspectParams(sessionId: sessionId, ifRunning: ifRunning),
                                   timeout: .seconds(60))
    }

    func signIn(_ server: String) async throws -> SessionMcpSignInResult {
        let conn = try await channel()
        return try await conn.call(HostMethods.sessionMcpSignIn, SessionMcpServerParams(sessionId: sessionId, server: server),
                                   timeout: .seconds(60))
    }

    func reconnect(_ server: String) async throws {
        let conn = try await channel()
        _ = try await conn.call(HostMethods.sessionMcpReconnect, SessionMcpServerParams(sessionId: sessionId, server: server),
                                timeout: .seconds(60))
    }
}
