import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport

/// A stand-in connection, like the one web/tests/e2e.mjs gives SessionView.
final class FakeSource: SessionSource, @unchecked Sendable {
    private let lock = NSLock()
    var onSubscribe: @Sendable (SessionSubscribeParams) async throws -> SessionSubscribeResult
    private(set) var pageRequests: [SessionPageParams] = []
    private var pageAnswers: [CheckedContinuation<SessionPage, Error>] = []
    private(set) var cancelled: [String] = []
    let (eventStream, eventContinuation) = AsyncStream<SessionEventsParams>.makeStream()
    let (closedStream, closedContinuation) = AsyncStream<SubscriptionClosedParams>.makeStream()

    init(onSubscribe: @escaping @Sendable (SessionSubscribeParams) async throws -> SessionSubscribeResult) {
        self.onSubscribe = onSubscribe
    }

    func subscribe(_ params: SessionSubscribeParams) async throws -> SessionSubscribeResult {
        try await onSubscribe(params)
    }

    func page(_ params: SessionPageParams) async throws -> SessionPage {
        try await withCheckedThrowingContinuation { c in
            lock.withLock {
                pageRequests.append(params)
                pageAnswers.append(c)
            }
        }
    }

    var waitingPages: Int { lock.withLock { pageAnswers.count } }

    func answerPage(_ page: SessionPage) {
        let c = lock.withLock { pageAnswers.removeFirst() }
        c.resume(returning: page)
    }

    func cancel(sub: String) async { lock.withLock { cancelled.append(sub) } }
    func events() async -> AsyncStream<SessionEventsParams> { eventStream }
    func closedSubscriptions() async -> AsyncStream<SubscriptionClosedParams> { closedStream }

    func send(_ sub: String, _ events: [SessionEvent]) {
        eventContinuation.yield(SessionEventsParams(sub: sub, events: events))
    }
}

enum Make {
    static let session: Session = try! JSONDecoder().decode(Session.self, from: Data("""
        {"id":"s1","harness":"claude","cwd":"/tmp","mode":"ask","plan":false,"status":"idle",
         "backgroundTasks":[],"external":false,"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z"}
        """.utf8))

    static func item(_ ordinal: Int, _ text: String = "", turn: String = "t1") -> SessionItem {
        SessionItem(id: "i\(ordinal)", sessionId: "s1", turnId: turn, ordinal: ordinal, type: "assistant_message",
                    status: "completed", startedAt: "2026-12-01T00:00:00Z", body: .object(["text": .string(text)]))
    }

    static func snapshot(seq: Int, _ ordinals: Range<Int>, hasMore: Bool) -> SessionSubscribeResult {
        SessionSubscribeResult(sub: "sub-\(seq)", mode: .snapshot, snapshot: SessionSnapshot(
            seq: seq, session: session, turns: [], items: ordinals.map { item($0) }, requests: [], hasMore: hasMore))
    }

    static func page(_ ordinals: Range<Int>, hasMore: Bool) -> SessionPage {
        SessionPage(items: ordinals.map { item($0) }, turns: [], requests: [], hasMore: hasMore)
    }

    static func event(_ seq: Int, _ type: String, _ entity: some Encodable) -> SessionEvent {
        let value = try! JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(entity))
        return SessionEvent(seq: seq, at: "2026-12-01T00:00:00Z", type: type, sessionId: "s1", entity: value)
    }
}

@MainActor
func until(_ condition: () -> Bool, _ comment: Comment? = nil) async {
    for _ in 0..<2000 {
        if condition() { return }
        await Task.yield()
    }
    Issue.record(comment ?? "condition never became true")
}

@MainActor
struct SessionViewHistoryTests {
    /// web/tests/e2e.mjs historyChecks, step by step.
    @Test func theE2EHistoryScript() async throws {
        let subscribes = Counter()
        let source = FakeSource { _ in
            subscribes.value += 1
            return subscribes.value == 1 ? Make.snapshot(seq: 10, 200..<300, hasMore: true)
                                         : Make.snapshot(seq: 20, 300..<310, hasMore: false)
        }
        let view = SessionView(sessionId: "s1")
        await view.attach(source)
        #expect(view.state.phase == .live)
        #expect(view.state.items.count == 100)

        // 1. A live update to an item far below the window is held but not shown.
        source.send("sub-10", [Make.event(11, "item.updated", Make.item(50))])
        await until { view.seq == 11 }
        #expect(view.state.items.count == 100, "strayHidden")
        #expect(view.state.items.first?.ordinal == 200, "strayHidden")

        // 2. Paging reads from the window start, not from the stray.
        let older = Task { await view.older() }
        await until { source.waitingPages == 1 }
        #expect(source.pageRequests.last?.before == 200, "before === 200")

        // 3. The page makes one unbroken run; the stray is still hidden.
        source.answerPage(Make.page(100..<200, hasMore: true))
        await older.value
        #expect(view.state.items.count == 200, "contiguous")
        #expect(view.state.items.first?.ordinal == 100, "contiguous")
        #expect(view.state.items.last?.ordinal == 299, "contiguous")

        // 4. Streaming one item changes that entry only.
        let before = view.state.items
        source.send("sub-10", [Make.event(12, "item.updated", Make.item(299, "new text"))])
        await until { view.seq == 12 }
        let after = view.state.items
        #expect(after.count == before.count, "kept")
        #expect(after.last != before.last, "kept")
        #expect(Array(after.dropLast()) == Array(before.dropLast()), "kept")

        // 5. A page that answers after a fresh snapshot is dropped.
        let late = Task { await view.older() }
        await until { source.waitingPages == 1 }
        source.closedContinuation.yield(SubscriptionClosedParams(sub: "sub-10", reason: "behind"))
        await until { view.seq == 20 }
        source.answerPage(Make.page(0..<100, hasMore: true))
        await late.value
        #expect(view.state.items.count == 10, "lateDiscarded")
        #expect(view.state.items.first?.ordinal == 300, "lateDiscarded")
        #expect(view.state.hasMore == false, "lateDiscarded")
        #expect(view.state.loadingOlder == false, "lateDiscarded")
    }

    @Test func aSessionWithNoTurnsOpens() async throws {
        let raw = Data(#"{"sub":"a","mode":"snapshot","snapshot":{"seq":3,"session":\#(String(decoding: try JSONEncoder().encode(Make.session), as: UTF8.self)),"turns":null,"items":[],"requests":[],"hasMore":false}}"#.utf8)
        let result = try JSONDecoder().decode(SessionSubscribeResult.self, from: raw)
        let view = SessionView(sessionId: "s1")
        await view.attach(FakeSource { _ in result })
        #expect(view.state.phase == .live)
        #expect(view.state.error == nil)
        #expect(view.seq == 3)
    }

    @Test func duplicateEventsAreDroppedAndUnknownTypesAdvanceTheCursor() async {
        let view = SessionView(sessionId: "s1")
        let source = FakeSource { _ in Make.snapshot(seq: 5, 0..<3, hasMore: false) }
        await view.attach(source)
        source.send("sub-5", [Make.event(5, "item.updated", Make.item(9)), Make.event(6, "future.thing", ["x": 1])])
        await until { view.seq == 6 }
        #expect(view.state.items.count == 3)
    }

    @Test func eventsThatBeatTheSubscribeAnswerAreKept() async {
        let gate = Gate()
        let source = FakeSource { _ in
            await gate.wait()
            return SessionSubscribeResult(sub: "early", mode: .replay, events: [])
        }
        let view = SessionView(sessionId: "s1")
        let attach = Task { await view.attach(source) }
        await until { source.eventStream != nil }
        for _ in 0..<50 { await Task.yield() }
        source.send("early", [Make.event(1, "item.updated", Make.item(1))])
        for _ in 0..<50 { await Task.yield() }
        await gate.open()
        await attach.value
        await until { view.seq == 1 }
        #expect(view.state.items.map(\.ordinal) == [1])
    }

    @Test func aRemovedTurnTakesItsItemsAndAPageCannotBringThemBack() async {
        let source = FakeSource { _ in Make.snapshot(seq: 1, 10..<12, hasMore: true) }
        let view = SessionView(sessionId: "s1")
        await view.attach(source)
        let older = Task { await view.older() }
        await until { source.waitingPages == 1 }
        source.send("sub-1", [Make.event(2, "turn.removed", ["id": "gone"])])
        await until { view.seq == 2 }
        source.answerPage(SessionPage(items: [Make.item(5, turn: "gone"), Make.item(6)], turns: [], requests: [], hasMore: false))
        await older.value
        #expect(view.state.items.map(\.ordinal) == [6, 10, 11])
    }

    @Test func notFoundIsMissingAndRemovalIsMissing() async {
        let view = SessionView(sessionId: "s1")
        await view.attach(FakeSource { _ in throw RpcError(code: 404, message: "no such session", data: nil) })
        #expect(view.state.phase == .missing)

        let source = FakeSource { _ in Make.snapshot(seq: 1, 0..<1, hasMore: false) }
        let other = SessionView(sessionId: "s1")
        await other.attach(source)
        source.send("sub-1", [Make.event(2, "session.removed", ["id": "s1"])])
        await until { other.state.phase == .missing }
        #expect(other.state.session == nil)
    }

    @Test func aFailedResubscribeKeepsTheDataAndSaysWhy() async {
        let calls = Counter()
        let source = FakeSource { _ in
            calls.value += 1
            if calls.value == 1 { return Make.snapshot(seq: 1, 0..<2, hasMore: false) }
            throw RpcError(code: 500, message: "internal error in session.subscribe", data: nil)
        }
        let view = SessionView(sessionId: "s1")
        await view.attach(source)
        await view.open(source)
        #expect(view.state.phase == .live)
        #expect(view.state.error == "internal error in session.subscribe")
        #expect(view.state.items.count == 2)
    }

    @Test func aClosedChannelLeavesTheViewAsItWas() async {
        let calls = Counter()
        let source = FakeSource { _ in
            calls.value += 1
            if calls.value == 1 { return Make.snapshot(seq: 1, 0..<2, hasMore: false) }
            throw ChannelClosed(.known(.hostGone))
        }
        let view = SessionView(sessionId: "s1")
        await view.attach(source)
        await view.open(source)
        #expect(view.state.phase == .live)
        #expect(view.state.error == nil)
    }

    @Test func reattachingResumesFromTheCursorAndCancelsTheOldSubscription() async {
        let afters = Recorder<Int?>()
        let first = FakeSource { p in afters.add(p.after); return Make.snapshot(seq: 7, 0..<1, hasMore: false) }
        let second = FakeSource { p in afters.add(p.after); return SessionSubscribeResult(sub: "b", mode: .replay, events: []) }
        let view = SessionView(sessionId: "s1")
        await view.attach(first)
        await view.attach(second)
        #expect(afters.values == [0, 7])
        await until { first.cancelled == ["sub-7"] }
    }
}

final class Counter: @unchecked Sendable {
    private let lock = NSLock()
    private var _value = 0
    var value: Int {
        get { lock.withLock { _value } }
        set { lock.withLock { _value = newValue } }
    }
}

final class Recorder<T: Sendable>: @unchecked Sendable {
    private let lock = NSLock()
    private var _values: [T] = []
    var values: [T] { lock.withLock { _values } }
    func add(_ v: T) { lock.withLock { _values.append(v) } }
}

actor Gate {
    private var waiters: [CheckedContinuation<Void, Never>] = []
    private var isOpen = false
    func wait() async {
        if isOpen { return }
        await withCheckedContinuation { waiters.append($0) }
    }
    func open() {
        isOpen = true
        waiters.forEach { $0.resume() }
        waiters = []
    }
}
