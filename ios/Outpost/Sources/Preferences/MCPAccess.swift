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
    /// What to send a machine, once what it holds is known.
    struct Plan: Sendable {
        var level: MCPLevel
        var revision: Int
        var send: @Sendable (McpState) -> Bool = { _ in true }
    }

    struct Backend: Sendable {
        var hosts: @Sendable () async throws -> [RelayHost]
        /// Applies `plan` (or only reads, when nil) and answers what the machine holds; nil when it predates the setting.
        var apply: @Sendable (_ hostId: String, _ plan: Plan?) async throws -> McpState?
        var levelsOn: @Sendable () async -> Bool = { false }
        var setLevel: @Sendable (_ hostId: String, _ level: String) async throws -> Void = { _, _ in }
    }

    private(set) var hosts: [RelayHost]?
    private(set) var loadError: String?
    private(set) var status: [String: MachineMCPStatus] = [:]
    private(set) var busy = false
    /// Machine levels: the per-machine list moves to Device security, and only what failed to apply stays here.
    private(set) var levelsOn = false
    @ObservationIgnored private var version = 0
    @ObservationIgnored private let backend: Backend
    @ObservationIgnored private let preferences: AccountPreferences
    @ObservationIgnored private let account: @MainActor () -> String?
    private(set) var confirmed: MCPLevel?

    init(preferences: AccountPreferences, backend: Backend, account: @escaping @MainActor () -> String? = { nil }) {
        self.preferences = preferences
        self.backend = backend
        self.account = account
        confirmed = MCPConfirmed.read(account: account())
    }

    convenience init(app: AppModel) {
        let manager = app.transport.manager
        let relay = app.transport.relay
        let queue = MCPQueue()
        self.init(preferences: app.preferences, backend: Backend(
            hosts: { try await manager.fetchHosts() },
            apply: { hostId, plan in
                try await queue.run(hostId) {
                    try await Self.within(.seconds(20)) { try await Self.apply(plan, on: try await manager.connect(hostId)) }
                }
            },
            levelsOn: { (try? await relay.features())?["machine_levels"] == true },
            setLevel: { try await relay.setLevel($0, to: $1) }),
            account: app.account)
    }

    var setting: MCPLevel { MCPLevel(enabled: preferences.mcp, steer: preferences.mcpSteer) }

    /// What a machine's row shows: holding more than the setting is not fine.
    func shown(_ hostId: String) -> MachineMCPStatus {
        let status = status[hostId] ?? .checking
        if case .state(let s) = status, s.configured, MCPLevel(s).rank > setting.rank {
            return .failed("Still \(status.text.lowercased())")
        }
        return status
    }

    /// Machines the setting would give more than anyone chose on this device: they wait for Apply.
    var waiting: [RelayHost] {
        (hosts ?? []).filter { host in
            guard case .state(let s)? = status[host.hostId], s.configured else { return false }
            return MCPPolicy.decide(want: setting, has: MCPLevel(s), confirmed: confirmed) == .confirm
        }
    }

    /// Re-reads the account's setting first, so a change made on another device is what reaches the machines.
    /// If that read fails, the machines are only read: the defaults must never be applied in its place.
    func open() async {
        levelsOn = await backend.levelsOn()
        let before = version
        let fresh = await preferences.refresh()
        guard version == before else { return }
        guard fresh else { return await sync(nil) }
        let want = setting, confirmed = confirmed
        await sync(Plan(level: want, revision: preferences.mcpRevision) {
            MCPPolicy.unasked(want: want, has: $0, confirmed: confirmed)
        })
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

    /// A person's tap here: the tapped level is sent, not the relay's echo of it.
    func change(enabled: Bool, steer: Bool) async throws {
        version += 1
        busy = true
        defer { busy = false }
        let level = MCPLevel(enabled: enabled, steer: steer)
        try await preferences.save(["mcp": .bool(level.enabled), "mcpSteer": .bool(level.steer)])
        confirm(level)
        await sync(Plan(level: level, revision: preferences.mcpRevision))
    }

    /// The level a person saw and tapped Apply for, on the machines waiting for it. If the setting has become more
    /// since the tap, only what they saw goes out; if it has become less, that does.
    func applyWaiting(_ seen: MCPLevel) async {
        version += 1
        busy = true
        defer { busy = false }
        let level = setting.rank <= seen.rank ? setting : seen
        confirm(level)
        await sync(Plan(level: level, revision: preferences.mcpRevision))
    }

    private func confirm(_ level: MCPLevel) {
        MCPConfirmed.write(level, account: account())
        confirmed = level
    }

    private func sync(_ plan: Plan?) async {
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
        status = Dictionary(list.map { ($0.hostId, $0.online ? .checking : .offline) }, uniquingKeysWith: { $1 })
        let backend = backend
        // Plain tasks, not a task group: iOS 27.2 crashed in TaskGroup::offer when a child finished here.
        let checks = list.filter(\.online).map { host in
            Task { [weak self] in
                let result: MachineMCPStatus
                do {
                    result = try await backend.apply(host.hostId, plan).map { .state($0) } ?? .outdated
                } catch {
                    result = Self.status(for: error)
                }
                if let self, v == self.version { self.status[host.hostId] = result }
            }
        }
        await withTaskCancellationHandler {
            for check in checks { await check.value }
        } onCancel: {
            checks.forEach { $0.cancel() }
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
        if let closed = error as? ChannelClosed { return closed.reason.message }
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
    nonisolated static func apply(_ plan: Plan?, on conn: HostConnection) async throws -> McpState? {
        let has = try await conn.call(HostMethods.grantsList).mcp
        guard let plan, !(plan.level.enabled && !has.configured),
              plan.send(has) || MCPPolicy.offAgain(want: plan.level, revision: plan.revision, has: has) else { return has }
        return try await conn.call(HostMethods.mcpSet, MCPPolicy.message(plan.level, revision: plan.revision, has: has))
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
