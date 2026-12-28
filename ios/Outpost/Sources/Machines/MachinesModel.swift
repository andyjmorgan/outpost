import Foundation
import Observation
import OutpostModel
import OutpostTransport
import UIKit

extension AppModel {
    /// The owner's rename, then the machine's hostname, then the relay's name.
    func machineName(_ hostId: String, relay: RelayHost? = nil, hostname: String? = nil) -> String {
        if let name = machineNames[hostId] { return name }
        if let name = relay?.displayName, !name.isEmpty { return name }
        if let name = activity.displayNames[hostId] { return name }
        if let hostname, !hostname.isEmpty { return hostname }
        if let name = activity.hosts.first(where: { $0.hostId == hostId })?.machine { return name }
        if let name = relay?.name, !name.isEmpty { return name }
        if let name = activity.listedNames[hostId] { return name }
        return "Unnamed machine"
    }

    /// The name goes to the server for the account, so the web and other devices show it too. It shows here at once
    /// and goes back if the server refuses it.
    func rename(_ hostId: String, to name: String?) async {
        let before = machineNames[hostId]
        renameMachine(hostId, to: name)
        do {
            try await transport.relay.renameDevice(hostId, to: name ?? "")
            await activity.load()
            renameMachine(hostId, to: nil)
        } catch {
            renameMachine(hostId, to: before)
            let refused = (error as? RelayStatusError)?.status == 400
            toasts.show(OPToast(id: "rename-\(hostId)", kind: .error, title: "The machine was not renamed",
                                description: refused ? "A name is at most 64 characters." : "The server could not be reached."))
            UINotificationFeedbackGenerator().notificationOccurred(.error)
        }
    }

    /// The server forgets the machine and drops its socket; this device forgets its key and name.
    func removeMachine(_ hostId: String, name: String) async -> Bool {
        do {
            try await transport.relay.removeDevice(hostId)
        } catch let status as RelayStatusError where status.status == 404 {
        } catch {
            toasts.show(OPToast(id: "remove-\(hostId)", kind: .error, title: "\(name) was not removed",
                                description: "The server could not be reached."))
            UINotificationFeedbackGenerator().notificationOccurred(.error)
            return false
        }
        await transport.manager.forget(hostId)
        renameMachine(hostId, to: nil)
        toasts.show(OPToast(id: "remove-\(hostId)", kind: .success, title: "\(name) was removed"))
        UINotificationFeedbackGenerator().notificationOccurred(.success)
        await activity.load()
        return true
    }
}

/// The Machines list: the relay's hosts every 4 s while on screen.
@MainActor @Observable
final class MachinesListModel {
    private(set) var hosts: [RelayHost]?
    private(set) var failed = false
    @ObservationIgnored private var seen: Set<String>?
    @ObservationIgnored var onAdded: (RelayHost) -> Void = { _ in }

    init(hosts: [RelayHost]? = nil, failed: Bool = false) {
        self.hosts = hosts
        self.failed = failed
    }

    func load(_ manager: ConnectionManager) async {
        do {
            let list = try await manager.fetchHosts()
            for host in MachineText.added(previous: seen, now: list) { onAdded(host) }
            seen = Set(list.map(\.hostId))
            hosts = list
            failed = false
        } catch {
            failed = true
        }
    }

    func poll(_ manager: ConnectionManager) async {
        while !Task.isCancelled {
            await load(manager)
            try? await Task.sleep(for: .seconds(4))
        }
    }
}

/// One machine's detail: its connection, host.info, metrics and coding-agent updates.
@MainActor @Observable
final class MachineModel {
    enum State: Equatable {
        case connecting
        case ready
        case failed(code: String, message: String, retrying: Bool)
    }

    let hostId: String
    private(set) var state: State = .connecting
    private(set) var info: HostInfoResult?
    let metrics = HostMetricsStore()
    private(set) var newer: [String: String] = [:]
    /// The machine's Update CLIs when idle setting (nil from a host without it), and each CLI's last
    /// automatic update that failed while it is still behind.
    private(set) var autoUpdate: ToolsAutoUpdate?
    private(set) var autoFailed: [String: ToolAutoAttempt] = [:]
    private(set) var busy: String?
    private(set) var versions: [String: String] = [:]
    private var checked: [String: String] = [:]
    private(set) var accepting = false

    @ObservationIgnored private let manager: ConnectionManager
    @ObservationIgnored private var tasks: [Task<Void, Never>] = []
    @ObservationIgnored private var attaching = false
    @ObservationIgnored private var attached: HostConnection?
    @ObservationIgnored var toast: (OPToast) -> Void = { _ in }

    /// Kept per machine so an update in flight still reports after the screen is left and reopened.
    private static var cache: [String: MachineModel] = [:]

    static func shared(_ hostId: String, manager: ConnectionManager) -> MachineModel {
        if let model = cache[hostId] { return model }
        let model = MachineModel(hostId: hostId, manager: manager)
        cache[hostId] = model
        return model
    }

    static func forgetAll() {
        cache.values.forEach { $0.stop() }
        cache = [:]
    }

    init(hostId: String, manager: ConnectionManager) {
        self.hostId = hostId
        self.manager = manager
    }

    var scopes: Set<String> { Set(info?.scopes ?? []) }
    var connected: Bool { state == .ready }
    var canSteer: Bool { connected && scopes.contains("steer") }
    var canUpdate: Bool { connected && scopes.contains("admin") }
    var supportsHostUpdate: Bool { info?.host?.capabilities.contains("host.update") == true }
    var supportsAutoUpdate: Bool { autoUpdate != nil && info?.host?.capabilities.contains("tools.autoUpdate.set") == true }
    var hostname: String? { info?.host?.hostname }
    var home: String? { info?.host?.home }

    var retrying: Bool {
        if case .failed(_, _, let retrying) = state { retrying } else { false }
    }

    func start() {
        guard tasks.isEmpty else { return }
        tasks.append(Task { await attach() })
        let manager = manager, hostId = hostId
        tasks.append(Task { [weak self] in
            for await back in manager.back where back == hostId {
                await self?.attach()
            }
        })
    }

    func stop() {
        tasks.forEach { $0.cancel() }
        tasks = []
        metrics.stop()
    }

    /// The machine came back by another path (the Activity store's own dial, say).
    func reachedElsewhere() {
        guard !connected, retrying else { return }
        Task { await attach() }
    }

    func attach() async {
        guard !attaching else { return }
        attaching = true
        defer { attaching = false }
        if case .failed = state {} else { state = .connecting }
        do {
            let conn = try await manager.connect(hostId)
            let info = try await conn.call(HostMethods.hostInfo)
            self.info = info
            attached = conn
            state = .ready
            metrics.start(conn, intervalSeconds: ProcessInfo.processInfo.isLowPowerModeEnabled ? 5 : 3)
            await checkTools(conn)
            Task { [weak self] in
                let reason = await conn.waitForClose()
                guard let self, self.attached === conn, reason != .known(.localClose) else { return }
                self.metrics.stop()
                self.state = .failed(code: reason.code, message: reason.message, retrying: !reason.isFinal)
            }
        } catch let closed as ChannelClosed {
            metrics.stop()
            state = .failed(code: closed.reason.code, message: closed.reason.message, retrying: !closed.reason.isFinal)
            if !closed.reason.isFinal { await manager.recover(hostId) }
        } catch let rpc as RpcError {
            metrics.stop()
            state = .failed(code: "rpc \(rpc.code)", message: rpc.message, retrying: false)
        } catch {
            metrics.stop()
            let reason = CloseReason.error(String(describing: error))
            state = .failed(code: reason.code, message: reason.message, retrying: true)
            await manager.recover(hostId)
        }
    }

    /// Pull to refresh: host.info, tools.check and the metrics subscription again.
    func refresh() async {
        guard connected, let conn = try? await manager.connect(hostId) else {
            await attach()
            return
        }
        if let info = try? await conn.call(HostMethods.hostInfo) { self.info = info }
        metrics.start(conn, intervalSeconds: ProcessInfo.processInfo.isLowPowerModeEnabled ? 5 : 3)
        await checkTools(conn)
    }

    private func checkTools(_ conn: HostConnection) async {
        guard let result = try? await conn.call(HostMethods.toolsCheck, timeout: .seconds(30)) else { return }
        checked = Dictionary(result.tools.compactMap { t in t.current.isEmpty ? nil : (t.tool, MachineText.cleanVersion(t.current)) },
                             uniquingKeysWith: { $1 })
        newer = Dictionary(result.tools.compactMap { t in
            guard t.available, let latest = t.latest, !latest.isEmpty else { return nil }
            return (t.tool, latest)
        }, uniquingKeysWith: { $1 })
        autoUpdate = result.autoUpdate
        autoFailed = Dictionary(result.tools.compactMap { t in
            guard t.available, let last = t.lastAuto, !last.ok else { return nil }
            return (t.tool, last)
        }, uniquingKeysWith: { $1 })
    }

    func setAutoUpdate(_ enabled: Bool) {
        guard busy == nil, canUpdate, supportsAutoUpdate else { return }
        busy = "auto"
        Task {
            defer { busy = nil }
            do {
                let conn = try await manager.connect(hostId)
                autoUpdate = try await conn.call(HostMethods.toolsAutoUpdateSet, ToolsAutoUpdateSetParams(enabled: enabled), timeout: .seconds(15))
            } catch {
                let message = (error as? RpcError)?.message ?? (error as? ChannelClosed)?.reason.message ?? "The machine did not answer."
                toast(OPToast(id: "auto-update-\(hostId)", kind: .error, title: "The setting was not changed", description: message))
            }
        }
    }

    func version(_ tool: String) -> String? {
        if let after = versions[tool] ?? checked[tool] { return after }
        let raw = switch Harness(tool) {
        case .claude: info?.host?.claude?.version
        case .codex: info?.host?.codex?.version
        case .gemini: info?.host?.antigravity?.version
        case .grok: info?.host?.grok?.version
        case .opencode: info?.host?.opencode?.version
        case .pi: info?.host?.pi?.version
        }
        return raw.flatMap { $0.isEmpty ? nil : MachineText.cleanVersion($0) }
    }

    func update(_ tool: String) {
        guard busy == nil else { return }
        busy = tool
        let name = Harness(tool).displayName
        Task {
            defer { busy = nil }
            do {
                let conn = try await manager.connect(hostId)
                let result = try await conn.call(HostMethods.toolsUpdate, ToolsUpdateParams(tool: tool), timeout: .seconds(330))
                versions[tool] = result.after
                if result.changed {
                    toast(OPToast(id: "update-\(hostId)-\(tool)", kind: .success, title: "\(name) updated to \(result.after)",
                                  description: "New sessions use it."))
                } else {
                    toast(OPToast(id: "update-\(hostId)-\(tool)", kind: .success, title: "\(name) is up to date",
                                  description: result.after))
                }
                UINotificationFeedbackGenerator().notificationOccurred(.success)
                await checkTools(conn)
            } catch {
                let message = (error as? RpcError)?.message ?? (error as? ChannelClosed)?.reason.message ?? "The machine did not answer."
                toast(OPToast(id: "update-\(hostId)-\(tool)", kind: .error, title: "\(name) was not updated", description: message))
                UINotificationFeedbackGenerator().notificationOccurred(.error)
                if let conn = try? await manager.connect(hostId) { await checkTools(conn) }
            }
        }
    }

    func updateHost() {
        guard busy == nil, canUpdate, supportsHostUpdate else { return }
        busy = "host"
        Task {
            defer { busy = nil }
            do {
                let conn = try await manager.connect(hostId)
                let result = try await conn.call(HostMethods.hostUpdate, HostUpdateParams(force: true), timeout: .seconds(990))
                toast(OPToast(id: "update-\(hostId)-host", kind: .success,
                              title: result.restarting ? "Outpost \(result.version) installed" : "Outpost is up to date",
                              description: result.restarting ? "The machine is restarting." : result.version))
                if result.restarting {
                    _ = await conn.waitForClose()
                }
            } catch let error as RpcError {
                toast(OPToast(id: "update-\(hostId)-host", kind: .error, title: "Outpost was not updated", description: error.message))
            } catch {
                toast(OPToast(id: "update-\(hostId)-host", kind: .error, title: "Update outcome unknown",
                              description: "Check the Outpost version when the machine reconnects."))
            }
        }
    }

    /// The person said they reinstalled the agent: forget the old key and introduce this device again.
    func acceptNewKey() async {
        accepting = true
        defer { accepting = false }
        UINotificationFeedbackGenerator().notificationOccurred(.warning)
        state = .connecting
        _ = try? await manager.acceptNewKey(hostId)
        await attach()
    }

    /// For the gallery.
    static func preview(_ hostId: String, state: State, info: HostInfoResult? = nil, newer: [String: String] = [:],
                        busy: String? = nil, manager: ConnectionManager) -> MachineModel {
        let model = MachineModel(hostId: hostId, manager: manager)
        model.state = state
        model.info = info
        model.newer = newer
        model.busy = busy
        return model
    }
}
