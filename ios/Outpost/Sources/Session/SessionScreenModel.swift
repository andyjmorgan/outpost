import Foundation
import Observation
import OutpostModel
import OutpostTransport

/// One open session: its connection, its SessionView, and the composer's state.
@MainActor @Observable
final class SessionScreenModel {
    enum Connection: Equatable {
        case connecting
        case ready(scopes: Set<String>)
        case failed(CloseReason)
    }

    let hostId: String
    let sessionId: String
    let view: SessionView
    private(set) var connection: Connection = .connecting
    var draft: String {
        didSet { Self.drafts[key] = draft }
    }
    private(set) var sending = false
    private(set) var answering: Set<String> = []
    var error: String?

    @ObservationIgnored private let manager: ConnectionManager
    @ObservationIgnored private var tasks: [Task<Void, Never>] = []
    @ObservationIgnored private var commands: SessionCommands

    /// Drafts survive leaving the session and relaunching (an iOS proposal; the web keeps them in memory).
    @ObservationIgnored private static var drafts: [String: String] = {
        (UserDefaults.standard.dictionary(forKey: "outpost.drafts") as? [String: String]) ?? [:]
    }() {
        didSet { UserDefaults.standard.set(drafts, forKey: "outpost.drafts") }
    }

    private var key: String { "\(hostId)\n\(sessionId)" }

    init(hostId: String, sessionId: String, manager: ConnectionManager) {
        self.hostId = hostId
        self.sessionId = sessionId
        self.manager = manager
        view = SessionView(sessionId: sessionId)
        draft = Self.drafts["\(hostId)\n\(sessionId)"] ?? ""
        commands = SessionCommands(sessionId: sessionId) { try await manager.connect(hostId) }
    }

    var canSteer: Bool {
        if case .ready(let scopes) = connection { scopes.contains("steer") } else { false }
    }

    var session: Session? { view.state.session }

    var working: Bool { ["running", "starting"].contains(session?.status ?? "") }

    var showsStop: Bool { canSteer && ["starting", "running", "waiting"].contains(session?.status ?? "") }

    var canSend: Bool {
        canSteer && session != nil && !sending && !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var placeholder: String {
        guard case .ready = connection else { return "Waiting for the machine…" }
        if !canSteer { return "This device can only view this session" }
        if working { return "Steer the agent…" }
        if session?.agent != nil, let title = session?.title { return "Message \(title)…" }
        return session?.harness == "codex" ? "Message Codex…" : "Message Claude…"
    }

    /// Only with steer scope: a view-only client sees requests in the conversation instead.
    var pinnedRequest: SessionRequest? { canSteer ? view.state.pendingRequests.first : nil }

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
        view.dispose()
    }

    private func attach() async {
        do {
            let conn = try await manager.connect(hostId)
            let info = try await conn.call(HostMethods.hostInfo)
            connection = .ready(scopes: Set(info.scopes))
            await view.attach(HostSessionSource(conn))
            Task { [weak self] in
                let reason = await conn.waitForClose()
                if reason != .known(.localClose) { self?.connection = .failed(reason) }
            }
        } catch let closed as ChannelClosed {
            connection = .failed(closed.reason)
        } catch {
            connection = .failed(.error(String(describing: error)))
        }
    }

    func send() async {
        guard canSend else { return }
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        sending = true
        defer { sending = false }
        do {
            _ = try await commands.send(text)
            draft = ""
        } catch {
            self.error = Self.describe(error)
        }
    }

    func interrupt() async {
        do { _ = try await commands.interrupt() } catch { self.error = Self.describe(error) }
    }

    func answer(_ request: SessionRequest, decision: String, answers: [String: [String]]? = nil) async {
        answering.insert(request.id)
        defer { answering.remove(request.id) }
        do {
            _ = try await commands.answer(request, decision: decision, answers: answers)
        } catch {
            self.error = Self.describe(error)
        }
    }

    /// A failure shows as a toast and leaves the dialog's caller where it was.
    func fork(newSessionId: String, fromItemId: String, title: String) async -> Bool {
        do {
            _ = try await commands.fork(newSessionId: newSessionId, fromItemId: fromItemId, title: title)
            return true
        } catch {
            self.error = Self.describe(error)
            return false
        }
    }

    func stopTask(_ taskId: String) async {
        do { _ = try await commands.stopTask(taskId) } catch { self.error = Self.describe(error) }
    }

    func older() async { await view.older() }

    static func describe(_ error: Error) -> String {
        switch error {
        case let rpc as RpcError: rpc.message
        case let closed as ChannelClosed: closed.reason.message
        default: CloseReason.other("").message
        }
    }
}

