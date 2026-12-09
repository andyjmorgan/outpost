import Foundation

/// A port of web/src/session/activityFilters.ts: any chosen machine and any chosen repository; nothing chosen means all.
public struct ActivityFilter: Equatable, Sendable {
    public var machines: Set<String> = []
    public var repositories: Set<String> = []
    /// Only sessions flagged on this device.
    public var flagged = false

    /// Cannot collide with a GitHub owner/name.
    public static let noRepository = ":none"

    public init(machines: Set<String> = [], repositories: Set<String> = [], flagged: Bool = false) {
        self.machines = machines
        self.repositories = repositories
        self.flagged = flagged
    }

    public var isEmpty: Bool { machines.isEmpty && repositories.isEmpty && !flagged }
    public var count: Int { machines.count + repositories.count + (flagged ? 1 : 0) }

    public struct Option: Identifiable, Equatable, Sendable {
        public let id: String
        public let label: String
        public var detail: String?
    }

    /// Every confirmed GitHub repository, including one touched after the session started.
    public static func repositories(_ row: ActivityRow) -> [String] {
        var seen = Set<String>()
        return (row.session.repositories ?? []).compactMap { repo in
            guard let name = repo.github?.trimmingCharacters(in: .whitespaces).lowercased(), !name.isEmpty,
                  seen.insert(name).inserted else { return nil }
            return name
        }
    }

    public func apply(_ rows: [ActivityRow], isFlagged: (ActivityRow) -> Bool = { _ in false }) -> [ActivityRow] {
        rows.filter { row in
            if row.session.agent != nil || (!machines.isEmpty && !machines.contains(row.hostId)) { return false }
            if flagged, !isFlagged(row) { return false }
            guard !repositories.isEmpty else { return true }
            let repos = Self.repositories(row)
            return repos.isEmpty ? repositories.contains(Self.noRepository) : repos.contains { repositories.contains($0) }
        }
    }

    /// Choices come from every row, so applying a filter never hides the other choices.
    public static func options(_ rows: [ActivityRow], hosts: [ActivityHost], selected: ActivityFilter)
        -> (machines: [Option], repositories: [Option]) {
        var machines = Dictionary(hosts.map { ($0.hostId, Option(id: $0.hostId, label: $0.machine)) }, uniquingKeysWith: { a, _ in a })
        var repositories: [String: Option] = [:]
        var none = false
        for row in rows where row.session.agent == nil {
            machines[row.hostId] = Option(id: row.hostId, label: row.machine)
            let repos = Self.repositories(row)
            if repos.isEmpty { none = true }
            for id in repos { repositories[id] = repo(id) }
        }
        for id in selected.machines where machines[id] == nil { machines[id] = Option(id: id, label: id, detail: "Unavailable") }
        for id in selected.repositories where id != noRepository && repositories[id] == nil { repositories[id] = repo(id) }
        let order = { (a: Option, b: Option) in a.label.localizedStandardCompare(b.label) == .orderedAscending || (a.label == b.label && a.id < b.id) }
        var repos = repositories.values.sorted(by: order)
        if none || selected.repositories.contains(noRepository) { repos.append(Option(id: noRepository, label: "No GitHub repository")) }
        return (machines.values.sorted(by: order), repos)
    }

    private static func repo(_ id: String) -> Option {
        let parts = id.split(separator: "/")
        return Option(id: id, label: parts.last.map(String.init) ?? id, detail: parts.count > 1 ? String(parts[0]) : nil)
    }
}
