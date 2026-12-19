import Foundation
import Observation
import OutpostTransport

/// Activity's sections. A port of web/src/session/activityGroups.ts.
public struct ActivitySection: Identifiable, Equatable, Sendable {
    /// `active`, `idle`, `complete`, `ungrouped`, or a group's id.
    public var id: String
    public var label: String
    public var rows: [ActivityRow]
    public var group: ActivityGroup?
    public var foldedByDefault = false
    /// Drawn without a heading.
    public var bare = false

    public init(id: String, label: String, rows: [ActivityRow], group: ActivityGroup? = nil, foldedByDefault: Bool = false, bare: Bool = false) {
        self.id = id
        self.label = label
        self.rows = rows
        self.group = group
        self.foldedByDefault = foldedByDefault
        self.bare = bare
    }
}

public enum ActivitySections {
    private static func live(_ r: ActivityRow) -> Bool { r.session.archivedAt == nil }
    private static func active(_ r: ActivityRow) -> Bool { ["running", "starting", "waiting"].contains(r.session.status) }

    /// Active, Idle, Complete. `rank` puts pinned rows and fired reminders first.
    public static func byStatus(_ rows: [ActivityRow], rank: ([ActivityRow]) -> [ActivityRow]) -> [ActivitySection] {
        [ActivitySection(id: "active", label: "Active", rows: rank(rows.filter { live($0) && active($0) })),
         ActivitySection(id: "idle", label: "Idle", rows: rank(rows.filter { live($0) && !active($0) })),
         ActivitySection(id: "complete", label: "Complete", rows: rank(rows.filter { !live($0) }), foldedByDefault: true)]
    }

    /// Sessions in no group, then the groups in the account's order, then Complete. A membership naming a gone group counts as none.
    public static func byGroups(_ rows: [ActivityRow], groups: [ActivityGroup], members: [String: String],
                                rank: ([ActivityRow]) -> [ActivityRow]) -> [ActivitySection] {
        let ids = Set(groups.map(\.id))
        let groupOf = { (r: ActivityRow) -> String? in members[r.id].flatMap { ids.contains($0) ? $0 : nil } }
        let open = rows.filter(live)
        var inGroup: [String: [ActivityRow]] = [:]
        for r in open { if let id = groupOf(r) { inGroup[id, default: []].append(r) } }
        return [ActivitySection(id: "ungrouped", label: "Not in a group", rows: rank(open.filter { groupOf($0) == nil }), bare: true)]
            + groups.map { g in
                let mine = inGroup[g.id] ?? []
                return ActivitySection(id: g.id, label: g.name, rows: rank(mine), group: g, foldedByDefault: mine.isEmpty)
            }
            + [ActivitySection(id: "complete", label: "Complete", rows: rank(rows.filter { !live($0) }), foldedByDefault: true)]
    }

    /// The sidebar's list: open sessions in no group, then each group with something open. With `limit`, at most that many rows
    /// show across the open sections; a folded group's rows don't count.
    public static func sidebar(_ rows: [ActivityRow], groups: [ActivityGroup], members: [String: String],
                               folded: (ActivitySection) -> Bool, limit: Int? = nil) -> [ActivitySection] {
        let sections = byGroups(rows, groups: groups, members: members) { $0 }.filter { $0.id != "complete" && !$0.rows.isEmpty }
        guard var left = limit else { return sections }
        return sections.compactMap { s in
            if s.group != nil, folded(s) { return s }
            guard left > 0 else { return nil }
            var kept = s
            kept.rows = Array(s.rows.prefix(left))
            left -= kept.rows.count
            return kept
        }
    }

    /// A group's open pull requests, and how many of its sessions wait on the person.
    public static func rollup(_ rows: [ActivityRow]) -> (openPRs: Int, waiting: Int) {
        rows.reduce(into: (0, 0)) { total, r in
            total.0 += (r.session.pullRequests ?? []).filter { $0.state.rawValue == "open" }.count
            if r.session.needsYou { total.1 += 1 }
        }
    }

    /// The order with one group moved up (-1) or down (1); nil when it is already at that end.
    public static func moved(_ ids: [String], _ id: String, by: Int) -> [String]? {
        guard let i = ids.firstIndex(of: id), ids.indices.contains(i + by) else { return nil }
        var next = ids
        next.swapAt(i, i + by)
        return next
    }

    /// What the server would make of a name: trimmed, one line, 1 to 64 characters. Nil if it would refuse it.
    public static func name(_ name: String) -> String? {
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, trimmed.count <= 64,
              !trimmed.unicodeScalars.contains(where: { $0.value < 0x20 || $0.value == 0x7f }) else { return nil }
        return trimmed
    }

    /// Whether a section is folded: a group by its own fold, the rest by `folded`, else by default.
    public static func isFolded(_ s: ActivitySection, folded: [String: Bool]) -> Bool {
        if let group = s.group { return group.folded ?? s.foldedByDefault }
        return folded[s.id] ?? s.foldedByDefault
    }
}

/// The person's groups on Activity, kept by the server for the account. Changed here first, then put right from the server's answer.
@MainActor @Observable
public final class GroupsStore {
    public struct Backend: Sendable {
        public var list: @Sendable () async throws -> ActivityGroups
        public var create: @Sendable (String, UUID) async throws -> ActivityGroup
        public var rename: @Sendable (ActivityGroup, String) async throws -> ActivityGroup
        public var delete: @Sendable (ActivityGroup) async throws -> Void
        public var order: @Sendable ([String]) async throws -> Void
        public var fold: @Sendable (String, Bool?) async throws -> Void
        public var member: @Sendable (String, String, String?) async throws -> Void

        public init(list: @escaping @Sendable () async throws -> ActivityGroups,
                    create: @escaping @Sendable (String, UUID) async throws -> ActivityGroup,
                    rename: @escaping @Sendable (ActivityGroup, String) async throws -> ActivityGroup,
                    delete: @escaping @Sendable (ActivityGroup) async throws -> Void,
                    order: @escaping @Sendable ([String]) async throws -> Void,
                    fold: @escaping @Sendable (String, Bool?) async throws -> Void,
                    member: @escaping @Sendable (String, String, String?) async throws -> Void) {
            self.list = list
            self.create = create
            self.rename = rename
            self.delete = delete
            self.order = order
            self.fold = fold
            self.member = member
        }

        public static func relay(_ relay: RelayAPI) -> Backend {
            Backend(list: { try await relay.groups() },
                    create: { try await relay.createGroup(name: $0, requestKey: $1) },
                    rename: { try await relay.renameGroup($0, to: $1) },
                    delete: { try await relay.deleteGroup($0) },
                    order: { try await relay.setGroupOrder($0) },
                    fold: { try await relay.setGroupFolded($0, folded: $1) },
                    member: { try await relay.setGroupMember(hostId: $0, sessionId: $1, groupId: $2) })
        }
    }

    public private(set) var loaded = false
    public private(set) var groups: [ActivityGroup] = []
    /// Group id by row id (`host/session`).
    public private(set) var members: [String: String] = [:]
    @ObservationIgnored private let backend: Backend
    /// A read is on its way, edits made here are, or the server's groups changed meanwhile.
    @ObservationIgnored private var reading = false
    @ObservationIgnored private var writes = 0
    @ObservationIgnored private var stale = false
    @ObservationIgnored private var observer: (any NSObjectProtocol)?

    /// `changes` carries the relay's word that the groups changed elsewhere (`outpostGroupsChanged`).
    public init(backend: Backend, changes: NotificationCenter? = .default) {
        self.backend = backend
        observer = changes?.addObserver(forName: .outpostGroupsChanged, object: nil, queue: nil) { [weak self] _ in
            Task { @MainActor in self?.changedElsewhere() }
        }
    }

    /// The groups changed elsewhere: MCP, a machine, another device or this one. Read them again once nothing is on its
    /// way, so a burst of changes is one read and an edit made here isn't undone by an answer older than it. Nothing is
    /// read until something has shown them.
    public func changedElsewhere() {
        guard loaded else { return }
        if reading || writes > 0 {
            stale = true
            return
        }
        Task { await reload() }
    }

    private func settled() {
        guard stale, !reading, writes == 0 else { return }
        stale = false
        Task { await reload() }
    }

    public var byName: [ActivityGroup] { groups.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending } }

    public func group(of row: ActivityRow) -> String? { members[row.id] }

    /// Off, offline or refused: what is shown stays.
    public func reload() async {
        reading = true
        stale = false
        defer {
            reading = false
            settled()
        }
        guard let body = try? await backend.list() else { return }
        groups = body.groups
        members = Dictionary(body.members.map { ("\($0.hostId)/\($0.sessionId)", $0.groupId) }) { _, last in last }
        loaded = true
    }

    public func forget() {
        loaded = false
        groups = []
        members = [:]
    }

    @discardableResult
    public func create(_ name: String, requestKey: UUID) async throws -> ActivityGroup {
        let group = try await guarded { try await self.backend.create(name, requestKey) }
        if !groups.contains(where: { $0.id == group.id }) { groups.insert(group, at: 0) }
        return group
    }

    public func rename(_ group: ActivityGroup, to name: String) async throws {
        let renamed = try await guarded { try await self.backend.rename(group, name) }
        groups = groups.map { $0.id == renamed.id ? renamed : $0 }
    }

    /// For good. Its sessions stay where they are, in no group.
    public func delete(_ group: ActivityGroup) async throws {
        try await guarded { try await self.backend.delete(group) }
        groups.removeAll { $0.id == group.id }
        members = members.filter { $0.value != group.id }
    }

    public func setMember(_ row: ActivityRow, groupId: String?) async throws {
        let before = members[row.id]
        members[row.id] = groupId
        do {
            try await guarded { try await self.backend.member(row.hostId, row.session.id, groupId) }
        } catch {
            members[row.id] = before
            throw error
        }
    }

    public func setOrder(_ ids: [String]) async throws {
        let before = groups
        let at = Dictionary(ids.enumerated().map { ($1, $0) }) { a, _ in a }
        groups = groups.enumerated().sorted { (at[$0.element.id] ?? -1, $0.offset) < (at[$1.element.id] ?? -1, $1.offset) }.map(\.element)
        do { try await guarded { try await self.backend.order(ids) } } catch {
            groups = before
            throw error
        }
    }

    public func setFolded(_ id: String, folded: Bool?) async throws {
        let before = groups
        groups = groups.map { var g = $0; if g.id == id { g.folded = folded }; return g }
        do { try await guarded { try await self.backend.fold(id, folded) } } catch {
            groups = before
            throw error
        }
    }

    /// Puts a session that was just started into a group.
    public func assign(hostId: String, sessionId: String, groupId: String) async throws {
        let key = "\(hostId)/\(sessionId)"
        members[key] = groupId
        do { try await guarded { try await self.backend.member(hostId, sessionId, groupId) } } catch {
            members[key] = nil
            throw error
        }
    }

    /// Puts a fork in the group of the session it was made from, if that one is in a group.
    public func joinSource(hostId: String, from: String, to: String) async {
        if !loaded { await reload() }
        guard let group = members["\(hostId)/\(from)"] else { return }
        let key = "\(hostId)/\(to)"
        members[key] = group
        if (try? await backend.member(hostId, to, group)) == nil { members[key] = nil }
    }

    /// The server's codes, as the web words them.
    private func guarded<T>(_ call: @escaping () async throws -> T) async throws -> T {
        writes += 1
        defer {
            writes -= 1
            settled()
        }
        do { return try await call() } catch let error as RelayStatusError {
            switch error.status {
            case 409:
                Task { await reload() }
                throw GroupsError("This group was changed on another device. Try again.")
            case 422: throw GroupsError("Choose a name of 1 to 64 characters, on one line.")
            case 404:
                Task { await reload() }
                throw GroupsError("That group or session is no longer there.")
            default: throw GroupsError("Groups could not be saved (\(error.status)).")
            }
        } catch {
            throw GroupsError("Groups could not be saved. Check your connection.")
        }
    }
}

public struct GroupsError: Error, LocalizedError, Equatable {
    public let message: String
    public init(_ message: String) { self.message = message }
    public var errorDescription: String? { message }
}
