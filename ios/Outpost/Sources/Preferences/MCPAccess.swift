import os
import Observation
import OutpostTransport
import SwiftUI

/// What one machine holds of the account's MCP setting.
enum MachineMCPStatus: Equatable {
    case checking, offline, outdated
    case failed(String)
    case state(McpState)

    var text: String {
        switch self {
        case .checking: "Checking…"
        case .offline: "Offline"
        case .outdated: "Update Outpost here"
        case .failed(let message): message
        case .state(let s): !s.configured ? "No MCP service set up" : !s.enabled ? "Off" : s.steer ? "Read and steer" : "Read only"
        }
    }

    var tone: OutpostTone {
        switch self {
        case .checking, .offline: .muted
        case .outdated, .failed: .danger
        case .state(let s): !s.configured ? .danger : s.enabled ? .success : .muted
        }
    }
}

/// The setting itself grants nothing: each machine trusts the MCP key only when an owner device tells it to,
/// so this device applies the setting on opening Preferences and after every change.
@MainActor @Observable
final class MCPAccess {
    struct Backend: Sendable {
        var hosts: @Sendable () async throws -> [RelayHost]
        /// Applies `want` (or only reads, when nil) and answers what the machine holds; nil when it predates the setting.
        var apply: @Sendable (_ hostId: String, _ want: McpSetting?) async throws -> McpState?
        var levelsOn: @Sendable () async -> Bool = { false }
        var setLevel: @Sendable (_ hostId: String, _ level: String) async throws -> Void = { _, _ in }
        var events: @Sendable () async throws -> [AccessEvent] = { [] }
    }

    private(set) var hosts: [RelayHost]?
    private(set) var loadError: String?
    private(set) var status: [String: MachineMCPStatus] = [:]
    private(set) var busy = false
    /// Machine levels: the per-machine list moves to Device security, and only what failed to apply stays here.
    private(set) var levelsOn = false
    private(set) var events: [AccessEvent]?
    private(set) var eventsFailed = false
    @ObservationIgnored private var version = 0
    @ObservationIgnored private let backend: Backend
    @ObservationIgnored private let preferences: AccountPreferences

    init(preferences: AccountPreferences, backend: Backend) {
        self.preferences = preferences
        self.backend = backend
    }

    convenience init(app: AppModel) {
        let manager = app.transport.manager
        let relay = app.transport.relay
        let queue = MCPQueue()
        self.init(preferences: app.preferences, backend: Backend(
            hosts: { try await manager.fetchHosts() },
            apply: { hostId, want in
                try await queue.run(hostId) {
                    try await Self.within(.seconds(20)) { try await Self.apply(want, on: try await manager.connect(hostId)) }
                }
            },
            levelsOn: { (try? await relay.features())?["machine_levels"] == true },
            setLevel: { try await relay.setLevel($0, to: $1) },
            events: { try await relay.accessEvents() }))
    }

    var setting: McpSetting {
        McpSetting(enabled: preferences.mcp, steer: preferences.mcpSteer, fullAccess: preferences.mcpFullAccess,
                   revision: preferences.mcpRevision)
    }

    /// Re-reads the account's setting first, so a change made on another device is what reaches the machines.
    /// If that read fails, the machines are only read: the defaults must never be applied in its place.
    func open() async {
        levelsOn = await backend.levelsOn()
        if levelsOn { Task { await loadEvents() } }
        let before = version
        let fresh = await preferences.refresh()
        guard version == before else { return }
        await sync(fresh ? setting : nil)
    }

    func loadEvents() async {
        do {
            events = try await backend.events()
            eventsFailed = false
        } catch {
            eventsFailed = true
        }
    }

    /// Lowering never asks; the screen confirms a raise before calling this.
    func setLevel(_ hostId: String, to level: String) async throws {
        try await backend.setLevel(hostId, level)
        hosts = hosts?.map { host in
            guard host.hostId == hostId else { return host }
            var next = host
            next.level = level
            if next.access == "changed" { next.access = "applied" }
            return next
        }
    }

    func change(enabled: Bool, steer: Bool, fullAccess: Bool = false) async throws {
        version += 1
        busy = true
        defer { busy = false }
        try await preferences.save(["mcp": .bool(enabled), "mcpSteer": .bool(enabled && steer),
                                    "mcpFullAccess": .bool(enabled && steer && fullAccess)])
        await sync(setting)
    }

    private func sync(_ want: McpSetting?) async {
        version += 1
        let v = version
        let list: [RelayHost]
        do {
            list = try await backend.hosts()
        } catch {
            if v == version { loadError = Self.refusal(error) }
            return
        }
        guard v == version else { return }
        hosts = list
        loadError = nil
        status = Dictionary(uniqueKeysWithValues: list.map { ($0.hostId, $0.online ? .checking : .offline) })
        let backend = backend
        await withTaskGroup(of: (String, MachineMCPStatus).self) { group in
            for host in list where host.online {
                group.addTask {
                    do {
                        return (host.hostId, try await backend.apply(host.hostId, want).map { .state($0) } ?? .outdated)
                    } catch {
                        return (host.hostId, Self.status(for: error))
                    }
                }
            }
            for await (hostId, result) in group where v == version { status[hostId] = result }
        }
    }

    nonisolated static func status(for error: Error) -> MachineMCPStatus {
        if error is DecodingError { return .outdated }
        if let rpc = error as? RpcError {
            let text = rpc.message.lowercased()
            return text.contains("method not found") || text.contains("admin") ? .outdated : .failed(rpc.message)
        }
        return .failed(Self.refusal(error))
    }

    nonisolated static func refusal(_ error: Error) -> String {
        if let rpc = error as? RpcError { return rpc.message }
        if let status = error as? RelayStatusError, !status.body.isEmpty { return status.body }
        if error is CallTimedOut { return "Timed out" }
        return error.localizedDescription
    }

    /// A machine that never answers must not hold its row on Checking, nor the queue behind it. A task group would
    /// wait for a connect that ignores cancellation, so the deadline answers on its own.
    nonisolated static func within<T: Sendable>(_ limit: Duration, _ work: @escaping @Sendable () async throws -> T) async throws -> T {
        let once = OSAllocatedUnfairLock<CheckedContinuation<T, Error>?>(initialState: nil)
        let finish: @Sendable (Result<T, Error>) -> Void = { result in
            once.withLock { slot in
                slot?.resume(with: result)
                slot = nil
            }
        }
        return try await withCheckedThrowingContinuation { continuation in
            once.withLock { $0 = continuation }
            let worker = Task {
                do { finish(.success(try await work())) } catch { finish(.failure(error)) }
            }
            Task {
                try? await Task.sleep(for: limit)
                worker.cancel()
                finish(.failure(CallTimedOut(method: "mcp")))
            }
        }
    }

    /// Off is always sent, so it is ordered after another device's change under way. Turning on always goes to
    /// the machine, which fetches the key again, so a rotated secret is picked up.
    nonisolated static func apply(_ want: McpSetting?, on conn: HostConnection) async throws -> McpState? {
        let has = try await conn.call(HostMethods.grantsList).mcp
        guard let want, !(want.enabled && !has.configured) else { return has }
        return try await conn.call(HostMethods.mcpSet, want)
    }
}

/// One application at a time per machine, in the order asked, so a later setting is never overtaken by an earlier one.
actor MCPQueue {
    private var tails: [String: Task<Void, Never>] = [:]

    func run<T: Sendable>(_ hostId: String, _ work: @escaping @Sendable () async throws -> T) async throws -> T {
        let previous = tails[hostId]
        let task = Task<T, Error> {
            await previous?.value
            return try await work()
        }
        tails[hostId] = Task { _ = try? await task.value }
        return try await task.value
    }
}
