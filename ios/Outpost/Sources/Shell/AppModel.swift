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
    let marks = SessionMarks()
    let groups: GroupsStore
    let notes = AgentNotes()
    /// Groups on Activity are on for every account.
    let groupsOn = true
    /// The prompt-first New session layout is on for every account.
    let newSessionOn = true
    private(set) var agentMigrationOn = false
    /// Labs: Inbox for agent notes and unread worker sessions, in place of the Notes bell.
    private(set) var inboxOn = false
    /// The background_work Labs switch: the strip on Activity, on iPhone, for what runs on every machine.
    private(set) var backgroundWorkOn = false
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
        groups = GroupsStore(backend: .relay(transport.relay))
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
            let activity = activity, notes = notes
            await transport.manager.whenConnected { hostId, conn in
                Task { @MainActor in
                    for await notice in await conn.notifications(HostNotifications.operatorNotice) {
                        let row = notice.sessionId.flatMap { id in activity.rows.first { $0.hostId == hostId && $0.session.id == id } }
                        let machine = activity.hosts.first { $0.hostId == hostId }?.machine ?? activity.hostnames[hostId] ?? "A machine"
                        notes.remember(AgentNotes.note(notice, hostId: hostId, machine: machine, row: row))
                    }
                }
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
        Task { await refreshFeatures() }
    }

    func refreshFeatures() async {
        await transport.refreshHarnessFeatures()
        if let features = try? await transport.relay.features() {
            agentMigrationOn = features["agent_migration"] == true
            inboxOn = features["inbox"] == true
            backgroundWorkOn = features["background_work"] == true
        }
        await groups.reload()
    }

    /// Whether this account may change Inbox state on the machine.
    func inboxAllowed(_ hostId: String) -> Bool {
        activity.hosts.contains { $0.hostId == hostId && $0.inbox }
    }

    func unreadSpot(_ row: ActivityRow) -> Bool { inboxOn && row.session.unreadWorker }

    func markSession(_ row: ActivityRow, unread: Bool) {
        let activity = activity, toasts = toasts
        Task {
            do {
                try await activity.markSession(hostId: row.hostId, sessionId: row.session.id, unread: unread,
                                               upToSeq: unread ? nil : row.session.unreadSeq)
            } catch {
                toasts.show(OPToast(id: "unread-\(row.id)", kind: .error, title: AgentsBackend.refusal(error)))
            }
        }
    }

    @discardableResult
    func updateNote(_ entry: InboxEntry, _ action: InboxNoteAction) async -> Bool {
        do {
            try await activity.updateNote(hostId: entry.hostId, id: entry.note.id, action: action)
            return true
        } catch {
            toasts.show(OPToast(id: "note-\(entry.id)", kind: .error, title: AgentsBackend.refusal(error)))
            return false
        }
    }

    func questionCommands(_ entry: InboxQuestionEntry) -> SessionCommands {
        let manager = transport.manager, hostId = entry.hostId
        return SessionCommands(sessionId: entry.question.sessionId) { try await manager.connect(hostId) }
    }

    /// Runs a question command; a refusal is shown, in the words the web uses for a changed or closed question.
    func question(_ entry: InboxQuestionEntry, _ run: (SessionCommands) async throws -> Void) async -> Bool {
        do {
            try await run(questionCommands(entry))
            return true
        } catch {
            let reason = (error as? OutpostTransport.RpcError)?.data?["reason"]?.stringValue
            let title = reason == "revision" ? "The agent changed this question. Read it again before answering."
                : reason == "closed" ? "This question is already closed." : AgentsBackend.refusal(error)
            toasts.show(OPToast(id: "question-\(entry.id)", kind: .error, title: title))
            return false
        }
    }

    /// The named agent chosen in Preferences to decide handed-over questions, while it is online.
    var questionDelegate: QuestionDelegates.Agent? {
        guard let saved = preferences.questionDelegate else { return nil }
        return QuestionDelegates.chosen(saved, rows: activity.rows)
    }

    /// Hands a question to the chosen agent, then tells that agent in its chat. If it cannot be told, the question is
    /// taken back, so nothing waits on an agent that was never told.
    func handOver(_ entry: InboxQuestionEntry, to agent: QuestionDelegates.Agent, asker: String) async -> Bool {
        // The person's words carry only ids the app can check; refuse rather than send odd ones.
        guard let text = QuestionDelegates.handover(entry.question, asker: asker, machine: entry.machine, hostId: entry.hostId) else {
            toasts.show(OPToast(id: "question-\(entry.id)", kind: .error,
                                title: "This question cannot be handed over: its machine sent an id Outpost does not accept."))
            return false
        }
        guard await question(entry, { _ = try await $0.delegateQuestion(entry.question.id, to: agent) }) else { return false }
        let manager = transport.manager
        let chat = SessionCommands(sessionId: agent.sessionId) { try await manager.connect(agent.hostId) }
        do {
            _ = try await chat.send(text, delivery: .queue)
            toasts.show(OPToast(id: "question-\(entry.id)", kind: .success, title: "Handed to \(agent.name)"))
            return true
        } catch {
            _ = try? await questionCommands(entry).delegateQuestion(entry.question.id, to: nil)
            toasts.show(OPToast(id: "question-\(entry.id)", kind: .error, title: "\(agent.name) could not be told: \(AgentsBackend.refusal(error))"))
            return false
        }
    }

    func readAllNotes() {
        let activity = activity, hosts = activity.hosts.filter(\.inbox).map(\.hostId)
        Task {
            await withTaskGroup(of: Void.self) { group in
                for hostId in hosts { group.addTask { try? await activity.updateNote(hostId: hostId, id: nil, action: .read) } }
            }
        }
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
        groups.forget()
        notes.clear()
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

    /// Nil until Activity has loaded, so a start without a connection leaves the icon's count as it was.
    var appBadge: Int? {
        guard activity.loaded else { return nil }
        return Inbox.appBadge(needYou: badge(agents: false) + badge(agents: true), notes: activity.notes,
                              questions: activity.questions, inboxOn: inboxOn)
    }

    /// A haptic, and the push prompt, on an observed transition to a waiting state not seen before in this run.
    func noticeTransitions(open: (hostId: String, sessionId: String)?, navigation: AppNavigation) {
        guard activity.loaded else { return }
        var next: [String: String] = [:]
        for row in activity.rows {
            let key = "\(row.hostId)\n\(row.session.id)"
            let state = row.session.status == "waiting"
                ? "waiting\n\(row.session.pendingRequest?.id ?? row.session.updatedAt)" : row.session.status.rawValue
            next[key] = state
            let isOpen = row.hostId == open?.hostId && row.session.id == open?.sessionId
            if row.session.status != "waiting" || isOpen { continue }
            guard let previous = seenStates[key], previous != state, row.session.archivedAt == nil,
                  toasted.insert(key + "\n" + state).inserted else { continue }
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
