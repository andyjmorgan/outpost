import Foundation
import Observation
import OutpostTransport

/// What the Activity store needs from the transport. `ConnectionManager` in the app.
public protocol ActivityBackend: Sendable {
    func fetchHosts() async throws -> [RelayHost]
    func connect(_ hostId: String) async throws -> HostConnection
}

extension ConnectionManager: ActivityBackend {}

public struct ActivityRow: Identifiable, Equatable, Sendable {
    public var hostId: String
    public var machine: String
    /// Kept after its machine's connection dropped, because its worktree is still being prepared.
    public var stale: Bool
    public var session: Session
    public var title: String
    public var folder: String

    public init(hostId: String, machine: String, stale: Bool, session: Session, title: String, folder: String) {
        self.hostId = hostId
        self.machine = machine
        self.stale = stale
        self.session = session
        self.title = title
        self.folder = folder
    }

    /// Session ids are unique per machine only.
    public var id: String { "\(hostId)/\(session.id)" }
}

public struct ActivityHost: Equatable, Sendable {
    public var hostId: String
    public var machine: String
    public var manageAgents: Bool
    public var deleteAgents: Bool
    public var manageSchedules: Bool
    public var terminal: Bool
    /// Whether the machine offers Gemini (Antigravity ACP) and which permission modes it advertises.
    public var gemini = false
    public var geminiModes: [SessionMode]? = nil
    /// Whether the machine's Grok CLI can run sessions; one too old advertises no modes.
    public var grok = false
    public var grokModes: [SessionMode]? = nil
    public var openCodeModes: [SessionMode]? = nil
    public var piModes: [SessionMode]? = nil
    public var favoriteAgents = false
    public var remind = false
    public var multiSchedules = false
    public var pauseSchedules = false
    public var compactSchedules = false
    public var agentHome: String? = nil
    public var canCreateFolder = false
    /// Keeps Inbox notes and unread state for worker sessions, and lets this account change them.
    public var inbox = false
    public var home: String? = nil
    public var answerQuestions = false
    public var snoozeQuestions = false
    public var delegateQuestions = false
}

public struct MachineCounts: Equatable, Sendable {
    public var total: Int
    public var online: Int
    public var unreachable: Int
}

/// Every session on every online machine. A port of web/src/session/activity.ts.
@MainActor @Observable
public final class ActivityStore {
    public private(set) var loaded = false
    public private(set) var rows: [ActivityRow] = []
    public private(set) var machines: MachineCounts?
    public private(set) var hosts: [ActivityHost] = []
    /// Every Inbox note on the online machines, in no order.
    public private(set) var notes: [InboxEntry] = []
    /// Every question named agents filed on the online machines, in no order.
    public private(set) var questions: [InboxQuestionEntry] = []
    /// Each reachable machine's own hostname, before any name given on this device.
    public private(set) var hostnames: [String: String] = [:]
    /// The server's name for each listed machine, for one this device has not reached yet.
    public private(set) var listedNames: [String: String] = [:]
    /// Names given on this device, which win over the machine's hostname.
    public var renamed: [String: String] = [:] {
        didSet { if renamed != oldValue { publish() } }
    }

    @ObservationIgnored private let backend: ActivityBackend
    @ObservationIgnored private var byHost: [String: [ActivityRow]] = [:]
    @ObservationIgnored private var notesByHost: [String: [InboxNote]] = [:]
    @ObservationIgnored private var questionsByHost: [String: [Question]] = [:]
    @ObservationIgnored private var hostInfo: [String: ActivityHost] = [:]
    /// The owner's name for each machine on the server, when it has one.
    public private(set) var displayNames: [String: String] = [:]
    @ObservationIgnored private var watches: [String: Watch] = [:]
    @ObservationIgnored private var failed: Set<String> = []
    @ObservationIgnored private var poll: Task<Void, Never>?
    @ObservationIgnored private let pollEvery: Duration

    /// Each attempt is its own token, so a slow attempt that finishes after it was replaced leaves the newer one alone.
    @MainActor private final class Watch {
        let token = UUID()
        var feed: SessionsFeed?
        var inbox: InboxFeed?
        var closeTask: Task<Void, Never>?
    }

    public init(backend: ActivityBackend, pollEvery: Duration = .seconds(5)) {
        self.backend = backend
        self.pollEvery = pollEvery
    }

    /// Polls the machine list while the app is active; the per-machine feeds keep running either way.
    public func resume() {
        guard poll == nil else { return }
        let every = pollEvery
        poll = Task { [weak self] in
            while !Task.isCancelled {
                await self?.load()
                try? await Task.sleep(for: every)
            }
        }
    }

    public func pause() {
        poll?.cancel()
        poll = nil
    }

    public func load() async {
        let hosts: [RelayHost]
        do {
            hosts = try await backend.fetchHosts()
        } catch {
            loaded = true
            return
        }
        displayNames = Dictionary(hosts.compactMap { h in h.displayName.flatMap { $0.isEmpty ? nil : (h.hostId, $0) } }) { a, _ in a }
        listedNames = Dictionary(hosts.compactMap { h in (h.displayName ?? h.name).flatMap { $0.isEmpty ? nil : (h.hostId, $0) } }) { a, _ in a }
        let online = hosts.filter(\.online)
        let onlineIds = Set(online.map(\.hostId))
        for hostId in watches.keys where !onlineIds.contains(hostId) {
            stopWatching(hostId)
            disconnected(hostId, forget: false)
        }
        let listed = Set(hosts.map(\.hostId))
        byHost = byHost.filter { listed.contains($0.key) }
        failed = failed.filter { onlineIds.contains($0) }
        let started = online.filter { watches[$0.hostId] == nil }.map { host in
            let watch = Watch()
            watches[host.hostId] = watch
            return Task { await self.watch(host, watch) }
        }
        for attempt in started { await attempt.value }
        hostInfo = hostInfo.filter { watches[$0.key] != nil }
        machines = MachineCounts(total: hosts.count, online: online.count, unreachable: failed.count)
        loaded = true
        publish()
    }

    /// How long a machine whose path moved keeps its rows as they were, waiting for it to be back.
    static let moveGrace: Duration = .seconds(5)

    private func watch(_ host: RelayHost, _ watch: Watch, movedUntil: ContinuousClock.Instant? = nil) async {
        let hostId = host.hostId
        do {
            let conn = try await backend.connect(hostId)
            let info = try await conn.call(HostMethods.hostInfo)
            guard watches[hostId] === watch else { return }
            let scopes = Set(info.scopes)
            let capabilities = Set(info.host?.capabilities ?? [])
            let machine = info.host?.hostname ?? host.name ?? "Unnamed machine"
            let home = info.host?.home
            hostInfo[hostId] = ActivityHost(
                hostId: hostId, machine: machine,
                manageAgents: scopes.contains("admin") && capabilities.contains("agents.saveProfile"),
                deleteAgents: scopes.contains("admin") && capabilities.contains("agents.delete"),
                manageSchedules: scopes.contains("steer") && capabilities.contains("agents.getSchedule"),
                terminal: scopes.contains("terminal"),
                gemini: info.host?.antigravity.map { !$0.version.isEmpty && !($0.permissionModes ?? []).isEmpty } ?? false,
                geminiModes: info.host?.antigravity?.permissionModes,
                grok: info.host?.grok.map { !$0.version.isEmpty && !($0.permissionModes ?? []).isEmpty } ?? false,
                grokModes: info.host?.grok?.permissionModes,
                openCodeModes: info.host?.opencode.flatMap { $0.version.isEmpty ? nil : $0.permissionModes },
                piModes: info.host?.pi.flatMap { $0.version.isEmpty ? nil : $0.permissionModes },
                favoriteAgents: scopes.contains("admin") && capabilities.contains("agents.setFavorite"),
                remind: scopes.contains("steer") && capabilities.contains("session.remind"),
                multiSchedules: capabilities.contains("agents.multiSchedules"),
                pauseSchedules: capabilities.contains("agents.pauseSchedule"),
                compactSchedules: scopes.contains("steer") && capabilities.contains("agents.compactAfter"),
                agentHome: capabilities.contains("agents.cwd") ? home : nil,
                canCreateFolder: FileActionsAllowed(scopes: scopes, capabilities: capabilities).mkdir,
                inbox: scopes.contains("steer") && capabilities.contains("inbox.watch"),
                home: home,
                answerQuestions: scopes.contains("steer") && capabilities.contains("questions.answer"),
                snoozeQuestions: scopes.contains("steer") && capabilities.contains("questions.snooze"),
                delegateQuestions: scopes.contains("steer") && capabilities.contains("questions.delegate")
            )
            failed.remove(hostId)
            let feed = SessionsFeed(source: HostSessionsSource(conn), onChange: { [weak self] sessions in
                guard let self, self.watches[hostId] === watch else { return }
                self.byHost[hostId] = sessions.map { Self.row(hostId, machine, home, $0) }
                self.publish()
            }, onFail: { [weak self] _ in
                guard let self, self.watches[hostId] === watch else { return }
                self.failed.insert(hostId)
                self.stopWatching(hostId)
                self.disconnected(hostId, forget: true)
            })
            watch.feed = feed
            if capabilities.contains("inbox.watch") {
                let inbox = InboxFeed(source: HostInboxSource(conn)) { [weak self] notes, questions in
                    guard let self, self.watches[hostId] === watch else { return }
                    self.notesByHost[hostId] = notes
                    self.questionsByHost[hostId] = questions
                    self.publish()
                }
                watch.inbox = inbox
                Task { await inbox.start() }
            }
            watch.closeTask = Task { [weak self] in
                let reason = await conn.waitForClose()
                guard let self, self.watches[hostId] === watch else { return }
                if reason == .known(.relayMoved) { return self.moved(host, watch) }
                self.stopWatching(hostId)
                self.disconnected(hostId, forget: reason.isFinal || reason == .known(.revoked))
            }
            await feed.start()
        } catch {
            guard watches[hostId] === watch else { return }
            let reason = (error as? ChannelClosed)?.reason
            if let movedUntil, ContinuousClock.now < movedUntil, !(reason?.isFinal ?? false) {
                try? await Task.sleep(for: .milliseconds(300))
                guard watches[hostId] === watch else { return }
                return await self.watch(host, watch, movedUntil: movedUntil)
            }
            failed.insert(hostId)
            stopWatching(hostId)
            disconnected(hostId, forget: reason.map { $0.isFinal || $0 == .known(.revoked) } ?? false)
        }
    }

    /// The relay moved this machine's path: its rows stay as they are until the new snapshot replaces them.
    private func moved(_ host: RelayHost, _ old: Watch) {
        old.feed?.stop()
        old.inbox?.stop()
        let next = Watch()
        watches[host.hostId] = next
        Task { await self.watch(host, next, movedUntil: .now + Self.moveGrace) }
    }

    private func stopWatching(_ hostId: String) {
        guard let watch = watches.removeValue(forKey: hostId) else { return }
        watch.feed?.stop()
        watch.inbox?.stop()
        watch.closeTask?.cancel()
    }

    /// A dropped machine's rows go at once, except sessions still preparing a worktree, kept as stale.
    private func disconnected(_ hostId: String, forget: Bool) {
        notesByHost[hostId] = nil
        questionsByHost[hostId] = nil
        byHost[hostId] = forget ? [] : (byHost[hostId] ?? []).filter { $0.session.preparation != nil }.map {
            var row = $0
            row.stale = true
            return row
        }
        publish()
    }

    private func publish() {
        let renamed = renamed.merging(displayNames) { local, _ in local }
        hostnames = hostInfo.mapValues(\.machine)
        rows = byHost.values.flatMap { $0 }.map { row in
            var row = row
            if let name = renamed[row.hostId] { row.machine = name }
            return row
        }
        .sorted(by: Self.order)
        notes = notesByHost.flatMap { hostId, notes in
            let machine = renamed[hostId] ?? hostInfo[hostId]?.machine ?? "A machine"
            return notes.map { InboxEntry(hostId: hostId, machine: machine, note: $0) }
        }
        questions = questionsByHost.flatMap { hostId, questions in
            let machine = renamed[hostId] ?? hostInfo[hostId]?.machine ?? "A machine"
            return questions.map { InboxQuestionEntry(hostId: hostId, machine: machine, question: $0) }
        }
        hosts = hostInfo.values.map { host in
            var host = host
            if let name = renamed[host.hostId] { host.machine = name }
            return host
        }
        .sorted { $0.hostId < $1.hostId }
    }

    public func markSession(hostId: String, sessionId: String?, unread: Bool, upToSeq: Int? = nil) async throws {
        let params = InboxMarkSessionParams(sessionId: sessionId, unread: unread, upToSeq: upToSeq)
        _ = try await backend.connect(hostId).call(HostMethods.inboxMarkSession, params)
    }

    /// Without `id`, read or dismiss applies to every note on the machine.
    public func updateNote(hostId: String, id: String?, action: InboxNoteAction) async throws {
        _ = try await backend.connect(hostId).call(HostMethods.inboxUpdateNote, InboxUpdateNoteParams(id: id, action: action))
    }

    /// One question in full, with its history.
    public func readQuestion(hostId: String, id: String) async throws -> Question {
        try await backend.connect(hostId).call(HostMethods.questionsRead, QuestionsReadParams(id: id))
    }

    /// Live sessions keep their places: last-update order would reshuffle them as they work.
    static func order(_ a: ActivityRow, _ b: ActivityRow) -> Bool {
        let live = { (row: ActivityRow) in row.session.activityRank <= 1 }
        if live(a), live(b) {
            let ca = Timestamp.parse(a.session.createdAt), cb = Timestamp.parse(b.session.createdAt)
            if ca != cb { return (ca ?? .distantPast) > (cb ?? .distantPast) }
            return a.id < b.id
        }
        if a.session.activityRank != b.session.activityRank { return a.session.activityRank < b.session.activityRank }
        let da = Timestamp.parse(a.session.updatedAt), db = Timestamp.parse(b.session.updatedAt)
        if da != db { return (da ?? .distantPast) > (db ?? .distantPast) }
        return a.id < b.id
    }

    static func row(_ hostId: String, _ machine: String, _ home: String?, _ session: Session) -> ActivityRow {
        ActivityRow(hostId: hostId, machine: machine, stale: false, session: session,
                    title: session.displayTitle, folder: folder(session.cwd, home: home))
    }

    /// `cwd` with the machine's home shown as `~`.
    static func folder(_ cwd: String, home: String?) -> String {
        guard let home, !home.isEmpty else { return cwd }
        if cwd == home { return "~" }
        if cwd.hasPrefix(home + "/") { return "~" + cwd.dropFirst(home.count) }
        return cwd
    }
}

/// RFC 3339 timestamps with up to nanosecond fractions, as the host writes them.
public enum Timestamp {
    public static func parse(_ text: String) -> Date? {
        fast(text) ?? formatted(text)
    }

    // ISO8601DateFormatter loads ICU tables on every call, which starved typing.
    static func fast(_ text: String) -> Date? {
        var u = Array(text.utf8)[...]
        func digits(_ n: Int) -> Int? {
            guard u.count >= n else { return nil }
            var v = 0
            for c in u.prefix(n) {
                guard c >= 48, c <= 57 else { return nil }
                v = v * 10 + Int(c - 48)
            }
            u = u.dropFirst(n)
            return v
        }
        func skip(_ c: UInt8) -> Bool {
            guard u.first == c else { return false }
            u = u.dropFirst()
            return true
        }
        guard let year = digits(4), skip(45), let month = digits(2), skip(45), let day = digits(2),
              skip(84), let hour = digits(2), skip(58), let minute = digits(2), skip(58), let second = digits(2),
              (1...12).contains(month), (1...31).contains(day), hour < 24, minute < 60, second < 61 else { return nil }
        var fraction = 0.0
        if skip(46) {
            var scale = 0.1, any = false
            while let c = u.first, c >= 48, c <= 57 {
                fraction += Double(c - 48) * scale
                scale /= 10
                any = true
                u = u.dropFirst()
            }
            guard any else { return nil }
        }
        var offset = 0
        if !skip(90) {
            guard let sign = u.first, sign == 43 || sign == 45 else { return nil }
            u = u.dropFirst()
            guard let h = digits(2), skip(58), let m = digits(2) else { return nil }
            offset = (h * 3600 + m * 60) * (sign == 45 ? -1 : 1)
        }
        guard u.isEmpty else { return nil }
        let y = month <= 2 ? year - 1 : year
        let era = (y >= 0 ? y : y - 399) / 400
        let yoe = y - era * 400
        let doy = (153 * (month + (month > 2 ? -3 : 9)) + 2) / 5 + day - 1
        let days = era * 146097 + yoe * 365 + yoe / 4 - yoe / 100 + doy - 719468
        let seconds = days * 86400 + hour * 3600 + minute * 60 + second - offset
        return Date(timeIntervalSince1970: Double(seconds) + fraction)
    }

    static func formatted(_ text: String) -> Date? {
        var s = text
        // ISO8601DateFormatter reads at most millisecond fractions; trim the rest.
        if let dot = s.firstIndex(of: "."), let end = s[dot...].firstIndex(where: { !$0.isNumber && $0 != "." }) {
            let fraction = s[s.index(after: dot)..<end]
            if fraction.count > 3 { s.replaceSubrange(s.index(after: dot)..<end, with: fraction.prefix(3)) }
        }
        return withFraction.date(from: s) ?? plain.date(from: s)
    }

    nonisolated(unsafe) private static let withFraction: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()

    nonisolated(unsafe) private static let plain: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f
    }()
}
