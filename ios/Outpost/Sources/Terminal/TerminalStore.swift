import Foundation
import Observation
import OutpostModel
import OutpostTransport

/// A tab in a machine's terminal: a login shell, or a tmux attach.
struct TerminalShell: Identifiable, Hashable {
    let id: String
    var title: String
    var command: [String]?
    var cwd: String?

    static func tmux(_ name: String) -> (title: String, command: [String]) {
        (name, ["tmux", "attach-session", "-t", name])
    }
}

/// One machine's open shells, as the web keeps them: one container per machine, a tab per shell.
struct MachineTerminals: Identifiable {
    let hostId: String
    var machine: String
    var shells: [TerminalShell]
    var active: String
    var id: String { hostId }
}

struct TerminalMachine: Identifiable, Hashable {
    let hostId: String
    let machine: String
    var id: String { hostId }
}

struct TmuxListing: Hashable {
    let hostId: String
    let machine: String
    let name: String
    let windows: Int
    let attached: Int
}

/// The terminals open in this app, kept outside any screen so moving around never ends one.
@MainActor @Observable
final class TerminalStore {
    private(set) var machines: [MachineTerminals] = []
    private(set) var tmux: [TmuxListing] = []
    @ObservationIgnored private var sessions: [String: TerminalSession] = [:]
    @ObservationIgnored let connectLink: @Sendable (String) async throws -> TerminalLink

    init(connect: @escaping @Sendable (String) async throws -> TerminalLink) {
        self.connectLink = connect
    }

    private static var stores: [ObjectIdentifier: TerminalStore] = [:]

    static func of(_ app: AppModel) -> TerminalStore {
        if let store = stores[ObjectIdentifier(app)] { return store }
        let transport = app.transport
        let store = TerminalStore { hostId in
            let manager = await MainActor.run { transport.manager }
            guard let link = try await manager.connect(hostId) as? TerminalLink else { throw NoTerminalLink() }
            return link
        }
        stores[ObjectIdentifier(app)] = store
        return store
    }

    func container(_ hostId: String) -> MachineTerminals? { machines.first { $0.hostId == hostId } }

    func session(_ shell: TerminalShell, hostId: String) -> TerminalSession {
        if let existing = sessions[shell.id] { return existing }
        let made = TerminalSession(client: TerminalClient(id: shell.id, hostId: hostId, command: shell.command, cwd: shell.cwd,
                                                          connect: connectLink))
        sessions[shell.id] = made
        let id = shell.id
        made.client.onExit = { [weak self] code in
            if code == 0 { self?.close(hostId: hostId, shell: id) }
        }
        return made
    }

    /// Opens a shell, or shows the one already attached to the same tmux session.
    func open(hostId: String, machine: String, title: String = "shell", command: [String]? = nil, cwd: String? = nil) {
        if let i = machines.firstIndex(where: { $0.hostId == hostId }) {
            machines[i].machine = machine
            if let command, let same = machines[i].shells.first(where: { $0.command == command }) {
                machines[i].active = same.id
                return
            }
            let shell = TerminalShell(id: Self.mint(), title: title, command: command, cwd: cwd)
            machines[i].shells.append(shell)
            machines[i].active = shell.id
        } else {
            let shell = TerminalShell(id: Self.mint(), title: title, command: command, cwd: cwd)
            machines.append(MachineTerminals(hostId: hostId, machine: machine, shells: [shell], active: shell.id))
        }
    }

    func openTmux(hostId: String, machine: String, name: String) {
        let t = TerminalShell.tmux(name)
        open(hostId: hostId, machine: machine, title: t.title, command: t.command)
    }

    func activate(hostId: String, shell: String) {
        guard let i = machines.firstIndex(where: { $0.hostId == hostId }) else { return }
        machines[i].active = shell
    }

    /// Closing the active tab shows the last one left; a machine with none is removed.
    func close(hostId: String, shell: String) {
        sessions.removeValue(forKey: shell)?.close()
        guard let i = machines.firstIndex(where: { $0.hostId == hostId }) else { return }
        machines[i].shells.removeAll { $0.id == shell }
        if machines[i].shells.isEmpty {
            machines.remove(at: i)
        } else if machines[i].active == shell {
            machines[i].active = machines[i].shells[machines[i].shells.count - 1].id
        }
    }

    func closeAll(hostId: String) {
        guard let container = container(hostId) else { return }
        for shell in container.shells { sessions.removeValue(forKey: shell.id)?.close() }
        machines.removeAll { $0.hostId == hostId }
    }

    /// Starts another shell with the same command in place of one that ended.
    func replace(hostId: String, shell: String) {
        guard let i = machines.firstIndex(where: { $0.hostId == hostId }),
              let j = machines[i].shells.firstIndex(where: { $0.id == shell }) else { return }
        sessions.removeValue(forKey: shell)?.close()
        var next = machines[i].shells[j]
        next = TerminalShell(id: Self.mint(), title: next.title, command: next.command, cwd: next.cwd)
        machines[i].shells[j] = next
        if machines[i].active == shell { machines[i].active = next.id }
    }

    func wake() {
        sessions.values.forEach { $0.client.wake() }
    }

    // MARK: tmux

    /// tmux.list on every machine that allows terminals; any failure is an empty list for that machine.
    func loadTmux(hosts: [ActivityHost]) async {
        let connect = connectLink
        let found = await withTaskGroup(of: [TmuxListing].self) { group in
            for host in hosts where host.terminal {
                group.addTask {
                    guard let link = try? await connect(host.hostId),
                          let value = try? await link.call("tmux.list", nil, timeout: .seconds(10)),
                          let result = try? value.decode(TmuxListResult.self), result.installed else { return [] }
                    return result.sessions.map {
                        TmuxListing(hostId: host.hostId, machine: host.machine, name: $0.name, windows: $0.windows, attached: $0.attached)
                    }
                }
            }
            var all: [[TmuxListing]] = []
            for await part in group { all.append(part) }
            return all
        }
        let queried = Set(hosts.map(\.hostId))
        let order = (tmux.map(\.hostId) + hosts.map(\.hostId)).reduce(into: [String]()) { if !$0.contains($1) { $0.append($1) } }
        let next = (tmux.filter { !queried.contains($0.hostId) } + found.flatMap { $0 }).sorted {
            (order.firstIndex(of: $0.hostId) ?? 0, $0.name) < (order.firstIndex(of: $1.hostId) ?? 0, $1.name)
        }
        if next != tmux { tmux = next }
    }

    /// Machines with open shells or tmux sessions, by name.
    var listed: [TerminalMachine] {
        var names: [String: String] = [:]
        for m in machines { names[m.hostId] = m.machine }
        for t in tmux { names[t.hostId] = t.machine }
        return names.map { TerminalMachine(hostId: $0.key, machine: $0.value) }
            .sorted { $0.machine.localizedStandardCompare($1.machine) == .orderedAscending }
    }

    private static func mint() -> String { "term-" + UUID().uuidString.lowercased() }
}

extension AppModel {
    var terminals: TerminalStore { TerminalStore.of(self) }
}
