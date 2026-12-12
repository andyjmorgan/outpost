import Foundation
import Observation
import UIKit
import UniformTypeIdentifiers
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
    @ObservationIgnored private var attached: HostConnection?
    var draft: String {
        didSet { Self.drafts[key] = draft }
    }
    private(set) var sending = false
    private(set) var reloading = false
    private(set) var attachments: [Attachment] = []
    private(set) var models: [CatalogModel] = []
    private(set) var home: String?
    /// The account's `followUp`: "queue" waits for the turn to end, anything else steers into it.
    var followUp = "steer"
    var workPhrases = true
    var quiet = true
    var requestDrafts: [String: RequestDraft] = [:]
    private(set) var openedLinks: Set<String> = []
    private(set) var recentTasks: [EndedTask] = []
    var detailsAsked = false
    private(set) var queuedBusy: Set<String> = []
    private(set) var hostname: String?
    private(set) var capabilities: Set<String> = []
    private(set) var antigravityModes: [SessionMode]?
    private(set) var grokModes: [SessionMode]?
    private(set) var openCodeModes: [SessionMode]?
    private(set) var piModes: [SessionMode]?
    private(set) var answering: Set<String> = []
    var error: String?
    var commit: CommitRef?

    @ObservationIgnored private let manager: ConnectionManager
    @ObservationIgnored private var tasks: [Task<Void, Never>] = []
    @ObservationIgnored private var commands: SessionCommands
    @ObservationIgnored private var reloadCommandId: String?
    /// The last failed send: resending the same content reuses its ids, so the machine does it once.
    @ObservationIgnored private var failedSend: (key: String, commandId: String, messageId: String)?
    @ObservationIgnored private var lastTasks: [SessionBackgroundTask]?
    @ObservationIgnored private var pruning: Task<Void, Never>?

    struct Attachment: Identifiable {
        let id = UUID()
        let preview: UIImage?
        var path: String?
        var error: String?
        var uploading: Bool { path == nil && error == nil }
    }

    /// Drafts survive leaving the session and relaunching (an iOS proposal; the web keeps them in memory).
    @ObservationIgnored private static var drafts: [String: String] = {
        (UserDefaults.standard.dictionary(forKey: "outpost.drafts") as? [String: String]) ?? [:]
    }() {
        didSet { saveDrafts() }
    }

    @ObservationIgnored private static var pendingSave: Task<Void, Never>?

    /// Written once typing pauses: rewriting every session's draft on each keystroke made typing lag.
    private static func saveDrafts() {
        pendingSave?.cancel()
        pendingSave = Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(600))
            guard !Task.isCancelled else { return }
            UserDefaults.standard.set(drafts, forKey: "outpost.drafts")
        }
    }

    static func forgetDrafts() {
        drafts = [:]
        pendingSave?.cancel()
        UserDefaults.standard.set(drafts, forKey: "outpost.drafts")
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

    /// Opening a session whose reminder has gone off is seeing it: the reminder is done.
    func clearFiredReminder() {
        guard session?.reminder?.firedAt != nil, canSteer, capabilities.contains("session.remind") else { return }
        let commands = commands
        Task { _ = try? await commands.remind(at: nil) }
    }

    func permissionModes(for harness: String) -> [SessionMode]? {
        switch harness {
        case "antigravity": antigravityModes
        case "grok": grokModes
        case "opencode": openCodeModes
        case "pi": piModes
        default: nil
        }
    }

    var opensCommits: Bool {
        if case .ready = connection { session != nil } else { false }
    }

    var working: Bool { ["running", "starting"].contains(session?.status ?? "") }

    /// Only while the agent works; when it waits on you, the request card has its own Stop.
    var showsStop: Bool { canSteer && working }

    var canInterrupt: Bool { canSteer && ["running", "starting", "waiting"].contains(session?.status ?? "") }

    var canSend: Bool {
        canSteer && session != nil && !sending && !attachments.contains(where: \.uploading)
            && (!draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || attachments.contains { $0.path != nil })
    }

    var canAttach: Bool {
        guard case .ready(let scopes) = connection else { return false }
        return scopes.contains("steer") && scopes.contains("files") && home != nil && session != nil
    }

    var placeholder: String {
        guard case .ready = connection else { return "Waiting for the machine…" }
        if !canSteer { return "This device can only view this session" }
        if working { return followUp == "queue" ? "Add to the queue…" : "Steer the agent…" }
        if session?.agent != nil, let title = session?.title { return "Message \(title)…" }
        return "Message \(Harness(session?.harness.rawValue ?? "").shortName)…"
    }

    var linkedRequestId: String?

    /// A notification focuses exactly its pending request. All actions still require steer scope.
    var pinnedRequest: SessionRequest? {
        guard canSteer || linkedRequestId != nil else { return nil }
        if let id = linkedRequestId {
            switch view.state.requestTarget(id) {
            case .child: return nil
            case .missing where view.state.hasMore: return nil
            default: break
            }
        }
        return view.state.pinnedRequest(linkedTo: linkedRequestId)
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
        pruning?.cancel()
        tasks.forEach { $0.cancel() }
        tasks = []
        view.dispose()
    }

    private func attach() async {
        do {
            let conn = try await manager.connect(hostId)
            let info = try await conn.call(HostMethods.hostInfo)
            home = info.host?.home
            hostname = info.host?.hostname
            capabilities = Set(info.host?.capabilities ?? [])
            antigravityModes = info.host?.antigravity?.permissionModes
            grokModes = info.host?.grok?.permissionModes
            openCodeModes = info.host?.opencode?.permissionModes
            piModes = info.host?.pi?.permissionModes
            attached = conn
            connection = .ready(scopes: Set(info.scopes))
            await view.attach(HostSessionSource(conn))
            Task { [weak self] in
                let reason = await conn.waitForClose()
                guard let self, self.attached === conn, reason != .known(.localClose) else { return }
                if reason == .known(.relayMoved) {
                    try? await Task.sleep(for: .seconds(5))
                    guard self.attached === conn else { return }
                }
                self.connection = .failed(reason)
            }
        } catch let closed as ChannelClosed {
            connection = .failed(closed.reason)
        } catch {
            connection = .failed(.error(String(describing: error)))
        }
    }

    /// Sends one of a reply's suggested answers as the next message, leaving the draft alone.
    func reply(_ text: String) async {
        guard canSteer, session != nil, !sending else { return }
        sending = true
        defer { sending = false }
        do {
            _ = try await commands.send(text, messageId: SessionCommands.mint("msg"), images: [],
                                        delivery: followUp == "queue" ? .queue : .steer, commandId: UUID().uuidString.lowercased())
        } catch {
            self.error = Self.describe(error)
        }
    }

    func composerCommands() async throws -> [ComposerCommand] {
        let conn = try await manager.connect(hostId)
        return try await conn.call(HostMethods.sessionCommands, SessionIdParams(sessionId: sessionId),
                                   timeout: .seconds(60)).commands
    }

    func send() async {
        guard canSend else { return }
        let answeringMessage = linkedRequestId.flatMap { view.state.requests[$0] }?.answer == .message
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        let sent = attachments.filter { $0.path != nil }
        let images = sent.compactMap(\.path)
        let key = ([text] + images).joined(separator: "\u{0}")
        let ids = failedSend?.key == key ? (failedSend!.commandId, failedSend!.messageId)
            : (UUID().uuidString.lowercased(), SessionCommands.mint("msg"))
        sending = true
        defer { sending = false }
        draft = ""
        do {
            _ = try await commands.send(text, messageId: ids.1, images: images,
                                        delivery: followUp == "queue" ? .queue : .steer, commandId: ids.0)
            if answeringMessage { linkedRequestId = nil }
            failedSend = nil
            attachments.removeAll { a in sent.contains { $0.id == a.id } }
        } catch {
            failedSend = (key, ids.0, ids.1)
            if draft.isEmpty { draft = text }
            self.error = Self.describe(error)
        }
    }

    // MARK: Attachments

    /// Prepared as the web does: small PNG, JPEG, WebP or GIF go as they are; anything else is
    /// scaled to 2000 px on its long edge and re-encoded as JPEG. Uploaded at once, so sending is instant.
    func attach(_ data: Data, type: UTType?) async {
        guard let home else { return }
        let preview = UIImage(data: data).map { $0.preparingThumbnail(of: CGSize(width: 132, height: 132)) ?? $0 }
        var attachment = Attachment(preview: preview)
        attachments.append(attachment)
        let id = attachment.id
        guard let (bytes, ext) = Self.prepare(data, type: type) else {
            update(id) { $0.error = "This image could not be read." }
            return
        }
        let path = home.replacingOccurrences(of: "/+$", with: "", options: .regularExpression)
            + "/.cache/outpost/attachments/\(sessionId)/\(UUID().uuidString.lowercased()).\(ext)"
        do {
            let conn = try await manager.connect(hostId)
            let written = try await conn.call(HostMethods.filesWrite,
                                              FilesWriteParams(path: path, data: bytes.base64EncodedString(), mkdirs: true),
                                              timeout: .seconds(60))
            attachment.path = written.path
            update(id) { $0.path = written.path }
        } catch {
            update(id) { $0.error = Self.describe(error) }
        }
    }

    func removeAttachment(_ id: UUID) {
        attachments.removeAll { $0.id == id }
    }

    private func update(_ id: UUID, _ change: (inout Attachment) -> Void) {
        if let i = attachments.firstIndex(where: { $0.id == id }) { change(&attachments[i]) }
    }

    nonisolated static func prepare(_ data: Data, type: UTType?) -> (Data, String)? {
        if data.count <= 1_500_000, let type {
            if type == .gif { return (data, "gif") }
            let kept: [UTType: String] = [.png: "png", .jpeg: "jpg"]
            if let ext = kept[type], let clean = ImageMetadata.stripped(data, typeIdentifier: type.identifier) { return (clean, ext) }
        }
        guard let image = UIImage(data: data) else { return nil }
        let scale = min(1, 2000 / max(image.size.width, image.size.height))
        let size = CGSize(width: (image.size.width * scale).rounded(), height: (image.size.height * scale).rounded())
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let jpeg = UIGraphicsImageRenderer(size: size, format: format).jpegData(withCompressionQuality: 0.85) { _ in
            image.draw(in: CGRect(origin: .zero, size: size))
        }
        return (jpeg, "jpg")
    }

    // MARK: Settings

    func loadModels() async {
        guard let harness = session?.harness, models.isEmpty else { return }
        do {
            let conn = try await manager.connect(hostId)
            models = try await conn.call(HostMethods.modelsList, HarnessParams(harness: harness, profile: session?.profile), timeout: .seconds(60)).models
        } catch {
            models = []
        }
    }

    func configure(_ args: [String: JSONValue]) async {
        do { _ = try await commands.configure(args) } catch { self.error = Self.describe(error) }
    }

    func reloadHarness() async -> Bool {
        guard !reloading else { return false }
        reloading = true
        defer { reloading = false }
        let id = reloadCommandId ?? UUID().uuidString.lowercased()
        reloadCommandId = id
        do {
            _ = try await commands.reload(commandId: id)
            reloadCommandId = nil
            return true
        } catch {
            self.error = Self.describe(error)
            return false
        }
    }

    func interrupt() async {
        do { _ = try await commands.interrupt() } catch { self.error = Self.describe(error) }
    }

    func answer(_ request: SessionRequest, decision: String, answers: [String: [String]]? = nil, feedback: String? = nil) async {
        answering.insert(request.id)
        defer { answering.remove(request.id) }
        do {
            _ = try await commands.answer(request, decision: decision, answers: answers, feedback: feedback)
            if linkedRequestId == request.id { linkedRequestId = nil }
        } catch {
            self.error = Self.describe(error)
        }
    }

    func markOpened(_ requestId: String) { openedLinks.insert(requestId) }

    /// Puts a fork where its source is, such as in the source's group.
    @ObservationIgnored var forked: (@MainActor (String) async -> Void)?

    func fork(newSessionId: String, fromItemId: String?, title: String) async -> String? {
        do {
            _ = try await commands.fork(newSessionId: newSessionId, fromItemId: fromItemId, title: title)
            await forked?(newSessionId)
            return nil
        } catch {
            return Self.describe(error)
        }
    }

    // MARK: Background work

    func noteBackgroundTasks(_ tasks: [SessionBackgroundTask]) {
        defer { lastTasks = tasks }
        guard let before = lastTasks else { return }
        let active = Set(tasks.map(\.id))
        let gone = before.filter { !active.contains($0.id) }
        guard !gone.isEmpty || recentTasks.contains(where: { active.contains($0.task.id) }) else { return }
        recentTasks = gone.map { EndedTask(task: $0, at: .now) } + recentTasks.filter { !active.contains($0.task.id) }
        prune()
    }

    private func prune() {
        pruning?.cancel()
        guard let oldest = recentTasks.map(\.at).min() else { return }
        pruning = Task { [weak self] in
            try? await Task.sleep(for: .seconds(max(0, oldest.addingTimeInterval(EndedTask.keptFor).timeIntervalSinceNow)))
            guard !Task.isCancelled, let self else { return }
            recentTasks.removeAll { $0.at.addingTimeInterval(EndedTask.keptFor) <= .now }
            prune()
        }
    }

    func taskOutput(_ taskId: String) async throws -> SessionTaskOutput {
        let conn = try await manager.connect(hostId)
        return try await conn.call(HostMethods.sessionTaskOutput, SessionTaskOutputParams(sessionId: sessionId, taskId: taskId))
    }

    func agentHistory(agentId: String, before: String?) async throws -> ClaudeHistoryResult {
        guard let native = session?.nativeId else { throw CancellationError() }
        let conn = try await manager.connect(hostId)
        return try await conn.call(HostMethods.claudeSessionsAgentHistory,
                                   ClaudeAgentHistoryParams(agentId: agentId, sessionId: native, limit: 100, before: before))
    }

    // MARK: Queued messages

    func sendNow(_ messageId: String) async {
        await queuedCommand(messageId) { try await $0.sendNow(messageId) }
    }

    func removeQueued(_ messageId: String) async {
        await queuedCommand(messageId) { try await $0.remove(messageId) }
    }

    /// Disabled until the machine answers, so a double tap can't send it twice.
    private func queuedCommand(_ id: String, _ run: (SessionCommands) async throws -> Int) async {
        guard !queuedBusy.contains(id) else { return }
        queuedBusy.insert(id)
        defer { queuedBusy.remove(id) }
        do { _ = try await run(commands) } catch { self.error = Self.describe(error) }
    }

    // MARK: Worktree setup

    /// Answers whether the machine took it; a refusal is left in `error`.
    func cancelSetup(attempt: String) async -> Bool {
        do { _ = try await commands.worktreeCancel(attempt: attempt); return true } catch {
            self.error = Self.describe(error)
            return false
        }
    }

    func retrySetup(attempt: String, branch: String, from: String, text: String?) async -> Bool {
        do { _ = try await commands.worktreeRetry(attempt: attempt, branch: branch, from: from, text: text); return true } catch {
            self.error = Self.describe(error)
            return false
        }
    }

    @ObservationIgnored private var images: [String: Task<UIImage, Error>] = [:]

    /// A path as an agent writes it: absolute, in the home folder, or relative to the session's folder.
    func loadImage(_ given: String) async throws -> UIImage {
        var path = given.replacingOccurrences(of: "^file://", with: "", options: .regularExpression)
        path = path.removingPercentEncoding ?? path
        if path.hasPrefix("~/"), let home { path = home + path.dropFirst() }
        else if !path.hasPrefix("/"), let cwd = session?.cwd {
            path = cwd.replacingOccurrences(of: "/+$", with: "", options: .regularExpression) + "/"
                + path.replacingOccurrences(of: "^\\./", with: "", options: .regularExpression)
        }
        if let hit = images[path] { return try await hit.value }
        let manager = manager, hostId = hostId
        let task = Task<UIImage, Error> { @MainActor in
            let conn = try await manager.connect(hostId)
            let file = try await conn.call(HostMethods.filesRead,
                                           FilesReadParams(path: path, maxBytes: 8 << 20, encoding: "base64", allowOutsideHome: true),
                                           timeout: .seconds(60))
            guard file.exists, !file.truncated, let data = Data(base64Encoded: file.content) else { throw CancellationError() }
            if let image = UIImage(data: data) { return image }
            if path.lowercased().hasSuffix(".svg"), let text = String(data: data, encoding: .utf8) {
                return try await DiagramRenderer.shared.rasterize(svg: text).image
            }
            throw CancellationError()
        }
        images[path] = task
        do { return try await task.value } catch { images[path] = nil; throw error }
    }

    func worktreeDraft() async throws -> WorktreeDraft {
        let conn = try await manager.connect(hostId)
        return try await conn.call(HostMethods.sessionWorktreeDraft, SessionIdParams(sessionId: sessionId))
    }

    func loopback(port: Int, pathAndQuery: String) async throws -> Int {
        let conn = try await manager.connect(hostId)
        return try await conn.call(HostMethods.httpLoopbackGet, HttpLoopbackGetParams(port: port, pathAndQuery: pathAndQuery)).status
    }

    func stopTask(_ taskId: String) async {
        do { _ = try await commands.stopTask(taskId) } catch { self.error = Self.describe(error) }
    }

    @discardableResult
    func rename(_ title: String) async -> Bool {
        do { _ = try await commands.rename(title); return true } catch { self.error = Self.describe(error); return false }
    }

    @discardableResult
    func archive(_ archived: Bool) async -> Bool {
        do { _ = try await commands.archive(archived); return true } catch { self.error = Self.describe(error); return false }
    }

    @discardableResult
    func delete() async -> Bool {
        do { _ = try await commands.delete(); return true } catch { self.error = Self.describe(error); return false }
    }

    func older() async { await view.older() }

    func channel() async throws -> HostConnection {
        try await manager.connect(hostId)
    }

    @discardableResult
    func compact() async -> Bool {
        do {
            _ = try await commands.send("/compact", delivery: .queue)
            return true
        } catch {
            self.error = Self.describe(error)
            return false
        }
    }

    static func describe(_ error: Error) -> String {
        switch error {
        case let rpc as RpcError: rpc.message
        case let closed as ChannelClosed: closed.reason.message
        default: CloseReason.other("").message
        }
    }
}

struct EndedTask: Equatable {
    static let keptFor: TimeInterval = 60
    let task: SessionBackgroundTask
    let at: Date
}

struct RequestDraft: Equatable {
    var picked: [String: [String]] = [:]
    var typed: [String: String] = [:]
    var touched: Set<String> = []
    var tab = 0
    var chatting = false
    var chat = ""

    init(defaults request: SessionRequest) {
        for q in request.questions {
            let labels = Set(q.options.map(\.label))
            let on = (q.default ?? []).filter { labels.contains($0) }
            if !on.isEmpty { picked[q.id] = on }
            if q.freeText, let text = q.default?.first(where: { !labels.contains($0) }) { typed[q.id] = text }
        }
    }

    /// A resolved card shows what was chosen: labels become picks, anything else the typed answer.
    init(resolution request: SessionRequest) {
        for q in request.questions {
            let values = request.resolution?.answers?[q.id] ?? []
            let labels = Set(q.options.map(\.label))
            picked[q.id] = values.filter { labels.contains($0) }
            typed[q.id] = values.filter { !labels.contains($0) }.joined(separator: ", ")
        }
    }
}
