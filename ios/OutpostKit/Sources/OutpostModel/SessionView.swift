import Foundation
import Observation
import OutpostTransport

/// What SessionView needs from a connection. A `HostConnection` in the app, a stand-in in tests.
public protocol SessionSource: AnyObject, Sendable {
    func subscribe(_ params: SessionSubscribeParams) async throws -> SessionSubscribeResult
    func page(_ params: SessionPageParams) async throws -> SessionPage
    func cancel(sub: String) async
    func events() async -> AsyncStream<SessionEventsParams>
    func closedSubscriptions() async -> AsyncStream<SubscriptionClosedParams>
}

/// A `HostConnection` as a session source.
public final class HostSessionSource: SessionSource {
    let conn: HostConnection

    public init(_ conn: HostConnection) { self.conn = conn }

    public func subscribe(_ params: SessionSubscribeParams) async throws -> SessionSubscribeResult {
        try await conn.call(HostMethods.sessionSubscribe, params)
    }

    public func page(_ params: SessionPageParams) async throws -> SessionPage {
        try await conn.call(HostMethods.sessionPage, params)
    }

    public func cancel(sub: String) async {
        _ = try? await conn.call(HostMethods.subscriptionCancel, SubscriptionCancelParams(sub: sub))
    }

    public func events() async -> AsyncStream<SessionEventsParams> {
        await conn.notifications(HostNotifications.sessionEvents)
    }

    public func closedSubscriptions() async -> AsyncStream<SubscriptionClosedParams> {
        await conn.notifications(HostNotifications.subscriptionClosed)
    }
}

/// One immutable view of an open session, for the UI.
public struct SessionState: Equatable, Sendable {
    public enum Phase: Equatable, Sendable { case loading, live, missing, error }

    public var phase: Phase = .loading
    /// Set with `.error`; also set while `.live` when a resubscribe failed but older data is kept.
    public var error: String?
    public var session: Session?
    /// Conversation order, oldest first: only the unbroken run read from the newest end.
    public var items: [SessionItem] = []
    public var turns: [String: SessionTurn] = [:]
    public var requests: [String: SessionRequest] = [:]
    public var hasMore = false
    public var loadingOlder = false

    /// Pending requests, oldest first. The first is the pinned one.
    public var pendingRequests: [SessionRequest] {
        requests.values.filter { $0.status == "pending" }.sorted { $0.createdAt < $1.createdAt }
    }
}

/// Holds one open session: subscribe, apply events, page back through history, resubscribe.
/// A port of SessionView in web/src/outpost/sessions.ts; the rules and why each exists are in the
/// spec note "Contract - Client bookkeeping (SessionView)".
@MainActor @Observable
public final class SessionView {
    public let sessionId: String
    public private(set) var state = SessionState()

    @ObservationIgnored private var session: Session?
    @ObservationIgnored private var items: [String: SessionItem] = [:]
    @ObservationIgnored private var ordered: [SessionItem]?
    @ObservationIgnored private var removedTurns: Set<String> = []
    @ObservationIgnored private var windowStart: Int?
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var turns: [String: SessionTurn] = [:]
    @ObservationIgnored private var requests: [String: SessionRequest] = [:]
    @ObservationIgnored private(set) var seq = 0
    @ObservationIgnored private var hasMore = false
    @ObservationIgnored private var loadingOlder = false
    @ObservationIgnored private var phase: SessionState.Phase = .loading
    @ObservationIgnored private var error: String?
    @ObservationIgnored private var source: SessionSource?
    @ObservationIgnored private var sub = ""
    @ObservationIgnored private var listeners: [Task<Void, Never>] = []
    /// Events whose `sub` isn't known yet: a subscribe is in flight and its answer may lag its first events.
    @ObservationIgnored private var early: [SessionEventsParams] = []
    @ObservationIgnored private var subscribing = false

    public static let pageSize = 100

    public init(sessionId: String) {
        self.sessionId = sessionId
    }

    // MARK: Connection

    public func attach(_ source: SessionSource) async {
        release()
        self.source = source
        let events = await source.events()
        let closed = await source.closedSubscriptions()
        guard self.source === source else { return }
        listeners = [
            Task { [weak self] in
                for await batch in events { self?.receive(batch, from: source) }
            },
            Task { [weak self] in
                for await notice in closed {
                    guard let self, self.source === source, notice.sub == self.sub else { continue }
                    await self.open(source)
                }
            },
        ]
        await open(source)
    }

    public func dispose() {
        release()
    }

    private func release() {
        listeners.forEach { $0.cancel() }
        listeners = []
        if let source, !sub.isEmpty {
            let sub = sub
            Task { await source.cancel(sub: sub) }
        }
        sub = ""
        source = nil
        early = []
    }

    private func receive(_ batch: SessionEventsParams, from source: SessionSource) {
        guard self.source === source else { return }
        if batch.sub != sub {
            if subscribing { early.append(batch) }
            return
        }
        batch.events.forEach(apply)
        publish()
    }

    /// Subscribes from where the view left off.
    func open(_ source: SessionSource) async {
        subscribing = true
        defer { subscribing = false }
        do {
            let result = try await source.subscribe(SessionSubscribeParams(sessionId: sessionId, after: seq))
            guard self.source === source else {
                await source.cancel(sub: result.sub)
                return
            }
            sub = result.sub
            if result.mode == .snapshot, let snapshot = result.snapshot {
                take(snapshot)
            } else {
                (result.events ?? []).forEach(apply)
            }
            for batch in early where batch.sub == sub { batch.events.forEach(apply) }
            early = []
            phase = .live
            error = nil
        } catch {
            guard self.source === source, !(error is ChannelClosed) else { return }
            if let rpc = error as? RpcError, rpc.code == 404 {
                phase = .missing
            } else {
                phase = session != nil ? .live : .error
                self.error = Self.refusal(error)
            }
        }
        publish()
    }

    /// A snapshot replaces everything, older pages included: the client is back to the newest window.
    private func take(_ snapshot: SessionSnapshot) {
        generation += 1
        session = snapshot.session
        items = Dictionary(snapshot.items.map { ($0.id, $0) }, uniquingKeysWith: { $1 })
        ordered = nil
        windowStart = Self.lowestOrdinal(snapshot.items)
        turns = Dictionary(snapshot.turns.map { ($0.id, $0) }, uniquingKeysWith: { $1 })
        removedTurns = []
        requests = Dictionary(snapshot.requests.map { ($0.id, $0) }, uniquingKeysWith: { $1 })
        seq = snapshot.seq
        hasMore = snapshot.hasMore
    }

    // MARK: Events

    func apply(_ event: SessionEvent) {
        guard event.seq > seq else { return }
        // Always advances, also for a type this client doesn't know, so the cursor never stalls.
        seq = event.seq
        switch event.type {
        case "session.updated":
            if let s = try? event.entity.decode(Session.self) { session = s }
        case "session.removed":
            session = nil
            phase = .missing
        case "turn.updated":
            if let t = try? event.entity.decode(SessionTurn.self) { turns[t.id] = t }
        case "turn.removed":
            guard let id = event.entity["id"]?.stringValue else { return }
            removedTurns.insert(id)
            turns[id] = nil
            let before = items.count
            items = items.filter { $0.value.turnId != id }
            if items.count != before { ordered = nil }
        case "item.updated":
            if let item = try? event.entity.decode(SessionItem.self) { place(item) }
        case "request.updated":
            if let r = try? event.entity.decode(SessionRequest.self) { requests[r.id] = r }
        default:
            break
        }
    }

    /// Upserts one item, keeping the sorted cache when it can.
    private func place(_ item: SessionItem) {
        let previous = items[item.id]
        items[item.id] = item
        guard var list = ordered else { return }
        if let previous, previous.ordinal == item.ordinal,
           let index = list.lastIndex(where: { $0.id == item.id }) {
            list[index] = item
            ordered = list
            return
        }
        if previous == nil, list.last.map({ $0.ordinal <= item.ordinal }) ?? true {
            list.append(item)
            ordered = list
            return
        }
        ordered = nil
    }

    // MARK: History

    /// Reads one page of older items. Scrolling up again retries after a failure.
    public func older() async {
        guard let source, hasMore, !loadingOlder else { return }
        guard let first = windowStart ?? Self.lowestOrdinal(Array(items.values)) else { return }
        let myGeneration = generation
        loadingOlder = true
        publish()
        defer {
            loadingOlder = false
            publish()
        }
        guard let page = try? await source.page(SessionPageParams(sessionId: sessionId, before: first, limit: Self.pageSize)),
              myGeneration == generation, self.source === source else { return }
        for item in page.items where items[item.id] == nil && !removedTurns.contains(item.turnId) {
            items[item.id] = item
            ordered = nil
        }
        for turn in page.turns where turns[turn.id] == nil && !removedTurns.contains(turn.id) {
            turns[turn.id] = turn
        }
        for request in page.requests where requests[request.id] == nil {
            requests[request.id] = request
        }
        hasMore = page.hasMore
        if let reached = Self.lowestOrdinal(page.items), reached < first { windowStart = reached }
        // With the whole history held, nothing below the window is a stray any more.
        if !page.hasMore { windowStart = Self.lowestOrdinal(Array(items.values)) }
    }

    // MARK: Publishing

    private func publish() {
        let list = ordered ?? items.values.sorted { $0.ordinal < $1.ordinal }
        ordered = list
        // Strays below the window are held, not shown, and never used as the paging cursor.
        let shown = windowStart.map { start in list.first.map { $0.ordinal < start } == true ? list.filter { $0.ordinal >= start } : list } ?? list
        state = SessionState(phase: phase, error: error, session: session, items: shown, turns: turns,
                             requests: requests, hasMore: hasMore, loadingOlder: loadingOlder)
    }

    static func lowestOrdinal(_ items: [SessionItem]) -> Int? {
        items.map(\.ordinal).min()
    }

    static func refusal(_ error: Error) -> String {
        if let rpc = error as? RpcError { return rpc.message }
        if let timedOut = error as? CallTimedOut { return "\(timedOut.method) timed out" }
        return String(describing: error)
    }
}
