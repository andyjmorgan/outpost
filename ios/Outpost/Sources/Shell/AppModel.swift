import Foundation
import Network
import Observation
import OutpostModel
import OutpostTransport
import OutpostWire
import SwiftUI

/// App-wide state: the transport, the Activity store and the needs-you signals. One per app, not per window.
@MainActor @Observable
final class AppModel {
    let transport: Transport
    private(set) var activity: ActivityStore
    let preferences: AccountPreferences
    let usage: UsageStore
    let favorites = FavoriteAgents()
    /// Renames made here that the server doesn't have yet.
    private(set) var machineNames: [String: String]
    @ObservationIgnored private let namesStore = MachineNames()
    @ObservationIgnored private var seenStates: [String: String] = [:]
    @ObservationIgnored private var toasted: Set<String> = []
    @ObservationIgnored private let network = NWPathMonitor()
    @ObservationIgnored private var networkWasDown = false

    /// The signed-in account's subject, which keys what was confirmed on this device.
    let account: @MainActor @Sendable () -> String?

    init(transport: Transport, account: @escaping @MainActor @Sendable () -> String? = { nil }) {
        self.transport = transport
        self.account = account
        activity = ActivityStore(backend: transport.manager)
        preferences = AccountPreferences(transport: transport)
        usage = UsageStore(transport: transport)
        machineNames = namesStore.all
        activity.renamed = machineNames
        usage.names = machineNames
        let manager = transport.manager
        network.pathUpdateHandler = { [weak self] path in
            let up = path.status == .satisfied
            Task { @MainActor in
                guard let self else { return }
                if up, self.networkWasDown { await manager.wake() }
                self.networkWasDown = !up
            }
        }
        network.start(queue: .global(qos: .utility))
        let preferences = preferences
        let relay = transport.relay
        let account = account
        Task {
            // A machine that has just trusted this phone gets the account's MCP setting, as the web carries it over.
            await transport.manager.whenTrusted { _, conn in
                guard await preferences.refresh() else { return }
                let (want, revision, confirmed) = await MainActor.run {
                    (MCPLevel(enabled: preferences.mcp, steer: preferences.mcpSteer), preferences.mcpRevision,
                     MCPConfirmed.read(account: account()))
                }
                let plan = MCPAccess.Plan(level: want, revision: revision) {
                    MCPPolicy.onTrust(want: want, has: $0, confirmed: confirmed)
                }
                _ = try? await MCPAccess.apply(plan, on: conn)
            }
            let reported = ShapeReports()
            await transport.manager.whenConnected { hostId, conn in
                guard await reported.claim(hostId) else { return }
                guard await preferences.refresh(), await MainActor.run(body: { preferences.shapeTelemetry }) else {
                    await reported.release(hostId)
                    return
                }
                do {
                    let shapes = try await conn.call(HostMethods.shapesList).shapes
                    guard !shapes.isEmpty else { return }
                    let version = try? await conn.call(HostMethods.hostInfo).host?.agentVersion
                    try await relay.reportShapes(agentVersion: version, shapes: shapes)
                } catch {
                    await reported.release(hostId)
                }
            }
        }
    }

    func setFavorite(_ favorite: Bool, hostId: String, sessionId: String) {
        Task {
            do {
                let params = AgentsSetFavoriteParams(sessionId: sessionId, action: favorite ? "add" : "remove")
                _ = try await transport.manager.connect(hostId).call(HostMethods.agentsSetFavorite, params)
                UISelectionFeedbackGenerator().selectionChanged()
            } catch {
                toasts.show(OPToast(id: "favorite-\(hostId)/\(sessionId)", kind: .error, title: AgentsBackend.refusal(error)))
            }
        }
    }

    func renameMachine(_ hostId: String, to name: String?) {
        namesStore.set(name, for: hostId)
        machineNames = namesStore.all
        activity.renamed = machineNames
        usage.names = machineNames
    }

    var toasts: ToastCenter { transport.toasts }

    func resume() {
        Task { await transport.manager.wake() }
        activity.resume()
        usage.start()
        Task { await preferences.refresh() }
    }

    func pause() {
        activity.pause()
        usage.stop()
    }

    /// Signing out: nothing from this account survives into the next one.
    func end() async {
        pause()
        network.cancel()
        MachineModel.forgetAll()
        AccountPreferences.forgetCache()
        SessionScreenModel.forgetDrafts()
        DiagramRenderer.shared.forgetCached()
        LocalAccountData.forget()
        URLCache.shared.removeAllCachedResponses()
        await transport.manager.end()
    }

    /// Waiting sessions, unarchived, other than the one on screen, in store order.
    func waiting(excluding open: (hostId: String, sessionId: String)?) -> [ActivityRow] {
        activity.rows.filter { row in
            row.session.needsYou && !(row.hostId == open?.hostId && row.session.id == open?.sessionId)
        }
    }

    func badge(agents: Bool) -> Int {
        activity.rows.filter { $0.session.needsYou && ($0.session.agent != nil) == agents }.count
    }

    /// Raises "Needs you" only on an observed transition to a waiting state not toasted before in this run.
    func noticeTransitions(open: (hostId: String, sessionId: String)?, navigation: AppNavigation) {
        guard activity.loaded else { return }
        var next: [String: String] = [:]
        for row in activity.rows {
            let key = "\(row.hostId)\n\(row.session.id)"
            let state = row.session.status == "waiting"
                ? "waiting\n\(row.session.pendingRequest?.id ?? row.session.updatedAt)" : row.session.status.rawValue
            next[key] = state
            let toastId = "needs-you\n\(key)"
            let isOpen = row.hostId == open?.hostId && row.session.id == open?.sessionId
            if row.session.status != "waiting" || isOpen {
                toasts.dismiss(toastId)
                continue
            }
            guard let previous = seenStates[key], previous != state, row.session.archivedAt == nil,
                  toasted.insert(key + "\n" + state).inserted else { continue }
            let hostId = row.hostId, sessionId = row.session.id, agent = row.session.agent != nil
            toasts.show(OPToast(id: toastId, kind: .needsYou, title: row.title, description: "Needs you · \(row.machine)",
                                actionLabel: "Open", action: { navigation.open(hostId: hostId, session: sessionId, agent: agent) },
                                duration: .seconds(8)))
            UINotificationFeedbackGenerator().notificationOccurred(.warning)
            Task { await PushNotifications.shared.askIfNeeded() }
        }
        seenStates = next
    }
}

/// Each machine's outlines go to the server once per launch; a failed attempt is tried again on the next connection.
private actor ShapeReports {
    private var sent: Set<String> = []
    func claim(_ hostId: String) -> Bool { sent.insert(hostId).inserted }
    func release(_ hostId: String) { sent.remove(hostId) }
}
