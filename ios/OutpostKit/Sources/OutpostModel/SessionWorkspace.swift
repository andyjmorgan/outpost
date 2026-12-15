import Foundation

/// Where the last session started on this device, per account and machine. Never the prompt, the
/// permissions or the generated branch name. A port of web/src/pages/sessionWorkspace.ts.
public struct SessionWorkspace: Codable, Equatable, Sendable {
    public enum Origin: String, Codable, Sendable { case folder, github }

    public var origin: Origin
    public var folder: String?
    public var repo: String?
    public var base: String?
    public var worktree: Bool
    public var groupId: String?

    public init(origin: Origin, folder: String? = nil, repo: String? = nil, base: String? = nil, worktree: Bool = false, groupId: String? = nil) {
        self.origin = origin
        self.folder = folder
        self.repo = repo
        self.base = base
        self.worktree = worktree
        self.groupId = groupId
    }

    /// A folder must be absolute, and a GitHub workspace must name its repository.
    public var valid: Bool {
        switch origin {
        case .folder: folder.map(PathText.isAbsolute) ?? false
        case .github: repo.map { !$0.isEmpty } ?? false
        }
    }

    /// The remembered group while it still exists.
    public func group(in ids: [String]) -> String? {
        groupId.flatMap { ids.contains($0) ? $0 : nil }
    }
}

public struct SessionWorkspaces {
    private let defaults: UserDefaults
    private let account: String

    public init(account: String, defaults: UserDefaults = .standard) {
        self.account = account
        self.defaults = defaults
    }

    private var key: String { "outpost.sessionWorkspace." + account }

    public var lastMachine: String? { defaults.string(forKey: key).flatMap { $0.isEmpty ? nil : $0 } }

    public func workspace(for hostId: String) -> SessionWorkspace? {
        guard let data = defaults.data(forKey: key + "/" + hostId),
              let workspace = try? JSONDecoder().decode(SessionWorkspace.self, from: data), workspace.valid else { return nil }
        return workspace
    }

    public func remember(_ workspace: SessionWorkspace, for hostId: String) {
        guard let data = try? JSONEncoder().encode(workspace) else { return }
        defaults.set(data, forKey: key + "/" + hostId)
        defaults.set(hostId, forKey: key)
    }
}
