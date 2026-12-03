import Foundation
import OutpostTransport

/// What a sessions feed needs from a connection.
public protocol SessionsSource: AnyObject, Sendable {
    func watch() async throws -> SessionsWatchResult
    func cancel(sub: String) async
    func events() async -> AsyncStream<SessionEventsParams>
    func closedSubscriptions() async -> AsyncStream<SubscriptionClosedParams>
}

extension HostSessionSource: SessionsSource {
    public func watch() async throws -> SessionsWatchResult {
        try await conn.call(HostMethods.sessionsWatch)
    }

    public func sessionsEvents() async -> AsyncStream<SessionEventsParams> {
        await conn.notifications(HostNotifications.sessionsEvents)
    }
}

/// Every session on one machine, kept live. A port of watchSessions in web/src/outpost/sessions.ts.
@MainActor
public final class SessionsFeed {
    public private(set) var sessions: [String: Session] = [:]
    private let source: SessionsSource
    private let onChange: @MainActor ([Session]) -> Void
    private let onFail: (@MainActor (Error) -> Void)?
    private let retryAfter: Duration
    private var sub = ""
    private var seq = 0
    private var live = true
    private var tasks: [Task<Void, Never>] = []

    /// With no `onFail`, a failed watch is retried after `retryAfter`.
    public init(source: SessionsSource, retryAfter: Duration = .seconds(5),
                onChange: @escaping @MainActor ([Session]) -> Void,
                onFail: (@MainActor (Error) -> Void)? = nil) {
        self.source = source
        self.onChange = onChange
        self.onFail = onFail
        self.retryAfter = retryAfter
    }

    public func start() async {
        let events = await source.events()
        let closed = await source.closedSubscriptions()
        tasks.append(Task { [weak self] in
            for await batch in events { self?.receive(batch) }
        })
        tasks.append(Task { [weak self] in
            for await notice in closed where notice.sub == self?.sub {
                await self?.watch()
            }
        })
        await watch()
    }

    public func stop() {
        live = false
        tasks.forEach { $0.cancel() }
        tasks = []
        if !sub.isEmpty {
            let source = source, sub = sub
            Task { await source.cancel(sub: sub) }
        }
    }

    /// Every (re)start is a full snapshot; `seq` only drops the overlap.
    private func watch() async {
        do {
            let result = try await source.watch()
            guard live else {
                await source.cancel(sub: result.sub)
                return
            }
            sub = result.sub
            seq = result.seq
            sessions = Dictionary(result.sessions.map { ($0.id, $0) }, uniquingKeysWith: { $1 })
            onChange(Array(sessions.values))
        } catch {
            guard live, !(error is ChannelClosed) else { return }
            sub = ""
            if let onFail {
                onFail(error)
            } else {
                let retryAfter = retryAfter
                tasks.append(Task { [weak self] in
                    try? await Task.sleep(for: retryAfter)
                    guard !Task.isCancelled else { return }
                    await self?.watch()
                })
            }
        }
    }

    private func receive(_ batch: SessionEventsParams) {
        guard live, batch.sub == sub else { return }
        for event in batch.events where event.seq > seq {
            seq = event.seq
            switch event.type {
            case "session.updated":
                if let session = try? event.entity.decode(Session.self) { sessions[session.id] = session }
            case "session.removed":
                sessions[event.sessionId] = nil
            default:
                break
            }
        }
        onChange(Array(sessions.values))
    }
}

/// `HostSessionSource` delivers `session.events` for SessionView; the feed listens to `sessions.events`.
public final class HostSessionsSource: SessionsSource {
    private let inner: HostSessionSource

    public init(_ conn: HostConnection) { inner = HostSessionSource(conn) }

    public func watch() async throws -> SessionsWatchResult { try await inner.watch() }
    public func cancel(sub: String) async { await inner.cancel(sub: sub) }
    public func events() async -> AsyncStream<SessionEventsParams> { await inner.sessionsEvents() }
    public func closedSubscriptions() async -> AsyncStream<SubscriptionClosedParams> { await inner.closedSubscriptions() }
}

extension Session {
    /// `title`, else the worktree branch being prepared, else the folder name, else "Untitled session".
    public var displayTitle: String {
        for candidate in [title, preparation?.branch, cwd.split(separator: "/").last.map(String.init)] {
            if let candidate, !candidate.isEmpty { return candidate }
        }
        return "Untitled session"
    }

    /// Activity order: waiting, then working, then failed, then idle, then anything else.
    public var activityRank: Int {
        switch status {
        case "waiting": 0
        case "running", "starting": 1
        case "failed": 2
        case "idle": 3
        default: 9
        }
    }
}
