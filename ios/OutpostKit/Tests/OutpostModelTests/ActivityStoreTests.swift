import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport

/// A machine that answers host.info and sessions.watch and can push notifications.
final class FakeMachine: HostConnection, @unchecked Sendable {
    let hostId: String
    private let lock = NSLock()
    var sessions: [Session]
    var notes: [InboxNote] = []
    var questions: [Question]?
    var scopes = ["view", "steer", "files", "terminal", "admin"]
    var openCode: ToolVersion?
    var pi: ToolVersion?
    var capabilities = ["agents.saveProfile", "agents.delete", "agents.getSchedule"]
    private var reason: CloseReason?
    private var closeWaiters: [CheckedContinuation<CloseReason, Never>] = []
    private var streams: [String: [AsyncStream<JSONValue>.Continuation]] = [:]

    init(hostId: String, sessions: [Session]) {
        self.hostId = hostId
        self.sessions = sessions
    }

    func call(_ method: String, _ params: JSONValue?, timeout: Duration) async throws -> JSONValue {
        if let reason = lock.withLock({ reason }) { throw ChannelClosed(reason) }
        switch method {
        case "host.info":
            return try encode(HostInfoResult(hostId: hostId, clientId: "c", scopes: scopes, host: HostHelloParams(
                deviceId: "d", instanceId: "i", startedAt: "2026-12-01T00:00:00Z", hostname: "studio-\(hostId)",
                os: "darwin", arch: "arm64", user: "dev", home: "/Users/dev", agentVersion: "dev", protocol: 1,
                capabilities: capabilities, opencode: openCode, pi: pi)))
        case "sessions.watch":
            return try encode(SessionsWatchResult(sub: "w-\(hostId)", seq: 10, sessions: sessions))
        case "inbox.watch":
            return try encode(InboxWatchResult(sub: "i-\(hostId)", notes: notes, questions: questions))
        default:
            return .object([:])
        }
    }

    func notifications(_ method: String) async -> AsyncStream<JSONValue> {
        let (stream, continuation) = AsyncStream<JSONValue>.makeStream()
        lock.withLock { streams[method, default: []].append(continuation) }
        return stream
    }

    func notify(_ method: String, _ params: JSONValue?) async {}
    func close() async { end(.known(.localClose)) }
    var closeReason: CloseReason? { lock.withLock { reason } }

    func waitForClose() async -> CloseReason {
        await withCheckedContinuation { c in
            lock.withLock { if let reason { c.resume(returning: reason) } else { closeWaiters.append(c) } }
        }
    }

    func end(_ r: CloseReason) {
        let waiters = lock.withLock { () -> [CheckedContinuation<CloseReason, Never>] in
            reason = r
            defer { closeWaiters = [] }
            return closeWaiters
        }
        waiters.forEach { $0.resume(returning: r) }
    }

    func push(_ method: String, _ params: some Encodable) {
        let value = try! encode(params)
        lock.withLock { streams[method] ?? [] }.forEach { $0.yield(value) }
    }

    private func encode(_ v: some Encodable) throws -> JSONValue {
        try JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(v))
    }
}

final class FakeBackend: ActivityBackend, @unchecked Sendable {
    private let lock = NSLock()
    var hosts: [RelayHost]
    var machines: [String: FakeMachine]

    init(_ machines: [FakeMachine]) {
        self.machines = Dictionary(uniqueKeysWithValues: machines.map { ($0.hostId, $0) })
        hosts = machines.map { RelayHost(hostId: $0.hostId, name: nil, os: nil, arch: nil, agentVersion: nil,
                                         enrolledAt: "x", online: true, connectedAt: nil, hostKey: "k") }
    }

    func fetchHosts() async throws -> [RelayHost] { lock.withLock { hosts } }
    func connect(_ hostId: String) async throws -> HostConnection {
        guard let m = lock.withLock({ machines[hostId] }), m.closeReason == nil else { throw ChannelClosed(.known(.hostOffline)) }
        return m
    }
    func setOnline(_ hostId: String, _ online: Bool) {
        lock.withLock {
            hosts = hosts.map { h in
                h.hostId == hostId ? RelayHost(hostId: h.hostId, name: nil, os: nil, arch: nil, agentVersion: nil,
                                               enrolledAt: "x", online: online, connectedAt: nil, hostKey: "k") : h
            }
        }
    }
}

func session(_ id: String, status: String, updated: String, title: String? = nil, cwd: String = "/Users/dev/work",
             preparing: Bool = false, created: String = "2026-12-01T00:00:00Z") -> Session {
    var json: [String: JSONValue] = [
        "id": .string(id), "harness": .string("claude"), "cwd": .string(cwd), "mode": .string("ask"),
        "plan": .bool(false), "status": .string(status), "backgroundTasks": .array([]), "external": .bool(false),
        "createdAt": .string(created), "updatedAt": .string(updated),
    ]
    if let title { json["title"] = .string(title) }
    if preparing {
        json["preparation"] = .object(["phase": .string("checkout"), "key": .string("k"), "attempt": .string("1"),
                                       "branch": .string("feature/x"), "from": .string("main"),
                                       "startedAt": .string("2026-12-01T00:00:00Z"), "reportedAt": .string("2026-12-01T00:00:00Z")])
    }
    return try! JSONValue.object(json).decode(Session.self)
}

@MainActor
struct ActivityStoreTests {
    @Test func openCodeModesFollowMachineInventory() async {
        let installed = FakeMachine(hostId: "a", sessions: [])
        installed.openCode = ToolVersion(version: "1.19.6", permissionModes: [.ask, .acceptEdits, .auto, .fullAccess])
        let old = FakeMachine(hostId: "b", sessions: [])
        old.openCode = ToolVersion(version: "1.0")
        let store = ActivityStore(backend: FakeBackend([installed, old]))
        await store.load()
        await until { store.hosts.count == 2 }
        #expect(store.hosts.first { $0.hostId == "a" }?.openCodeModes == [.ask, .acceptEdits, .auto, .fullAccess])
        #expect(store.hosts.first { $0.hostId == "b" }?.openCodeModes == nil)
    }

    @Test func piModesFollowMachineInventory() async {
        let installed = FakeMachine(hostId: "a", sessions: [])
        installed.pi = ToolVersion(version: "1.9.1", permissionModes: [.ask, .acceptEdits, .auto, .fullAccess])
        let old = FakeMachine(hostId: "b", sessions: [])
        old.pi = ToolVersion(version: "")
        let store = ActivityStore(backend: FakeBackend([installed, old]))
        await store.load()
        await until { store.hosts.count == 2 }
        #expect(store.hosts.first { $0.hostId == "a" }?.piModes == [.ask, .acceptEdits, .auto, .fullAccess])
        #expect(store.hosts.first { $0.hostId == "b" }?.piModes == nil)
    }

    @Test func liveRowsKeepTheirPlacesAsTheyWork() async {
        let a = FakeMachine(hostId: "a", sessions: [
            session("old", status: "running", updated: "2026-12-01T12:00:00Z", created: "2026-12-01T01:00:00Z"),
            session("new", status: "waiting", updated: "2026-12-01T09:00:00Z", created: "2026-12-01T02:00:00Z"),
            session("mid", status: "running", updated: "2026-12-01T13:00:00Z", created: "2026-12-01T01:30:00Z"),
        ])
        let store = ActivityStore(backend: FakeBackend([a]))
        await store.load()
        await until { store.rows.count == 3 }
        #expect(store.rows.map(\.id) == ["a/new", "a/mid", "a/old"])
    }

    @Test func rowsSortByStatusThenNewestFirst() async {
        let a = FakeMachine(hostId: "a", sessions: [
            session("1", status: "idle", updated: "2026-12-01T10:00:00.123456789Z", title: "old idle"),
            session("2", status: "waiting", updated: "2026-12-01T09:00:00Z"),
            session("3", status: "running", updated: "2026-12-01T11:00:00Z"),
        ])
        let b = FakeMachine(hostId: "b", sessions: [
            session("1", status: "idle", updated: "2026-12-01T12:00:00.5Z", cwd: "/Users/dev"),
            session("9", status: "nonsense", updated: "2026-12-01T13:00:00Z"),
        ])
        let store = ActivityStore(backend: FakeBackend([a, b]))
        await store.load()
        await until { store.rows.count == 5 }
        #expect(store.rows.map(\.id) == ["a/2", "a/3", "b/1", "a/1", "b/9"])
        #expect(store.rows[0].title == "work")
        #expect(store.rows[0].folder == "~/work")
        #expect(store.rows[2].folder == "~")
        #expect(store.rows[0].machine == "studio-a")
        #expect(store.machines == MachineCounts(total: 2, online: 2, unreachable: 0))
        #expect(store.hosts.first == ActivityHost(hostId: "a", machine: "studio-a", manageAgents: true, deleteAgents: true,
                                                   manageSchedules: true, terminal: true, home: "/Users/dev"))
    }

    @Test func eventsUpdateAndRemoveRowsAndDuplicatesAreDropped() async {
        let a = FakeMachine(hostId: "a", sessions: [session("1", status: "idle", updated: "2026-12-01T10:00:00Z")])
        let store = ActivityStore(backend: FakeBackend([a]))
        await store.load()
        await until { store.rows.count == 1 }
        let updated = session("1", status: "waiting", updated: "2026-12-01T10:05:00Z")
        let encoded = try! JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(updated))
        a.push("sessions.events", SessionEventsParams(sub: "w-a", events: [
            SessionEvent(seq: 9, at: "x", type: "session.updated", sessionId: "1", entity: encoded),
        ]))
        a.push("sessions.events", SessionEventsParams(sub: "w-a", events: [
            SessionEvent(seq: 11, at: "x", type: "session.updated", sessionId: "1", entity: encoded),
            SessionEvent(seq: 12, at: "x", type: "session.updated", sessionId: "2",
                         entity: try! JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(session("2", status: "idle", updated: "2026-12-01T10:06:00Z")))),
        ]))
        await until { store.rows.count == 2 }
        #expect(store.rows.first?.session.status == "waiting")
        a.push("sessions.events", SessionEventsParams(sub: "w-a", events: [
            SessionEvent(seq: 13, at: "x", type: "session.removed", sessionId: "1", entity: .object(["id": .string("1")])),
        ]))
        await until { store.rows.count == 1 }
        #expect(store.rows.first?.session.id == "2")
    }

    @Test func aDroppedMachineKeepsOnlyPreparingSessionsAsStale() async {
        let a = FakeMachine(hostId: "a", sessions: [
            session("1", status: "idle", updated: "2026-12-01T10:00:00Z"),
            session("2", status: "starting", updated: "2026-12-01T10:00:00Z", preparing: true),
        ])
        let store = ActivityStore(backend: FakeBackend([a]))
        await store.load()
        await until { store.rows.count == 2 }
        a.end(.known(.hostGone))
        await until { store.rows.count == 1 }
        #expect(store.rows.first?.session.id == "2")
        #expect(store.rows.first?.stale == true)
    }

    @Test func aMovedPathKeepsTheRowsUntilTheMachineIsBack() async throws {
        let a = FakeMachine(hostId: "a", sessions: [session("1", status: "idle", updated: "x")])
        let backend = FakeBackend([a])
        let store = ActivityStore(backend: backend)
        await store.load()
        await until { store.rows.count == 1 }
        let moved = FakeMachine(hostId: "a", sessions: [session("1", status: "idle", updated: "x"), session("2", status: "idle", updated: "x")])
        a.end(.known(.relayMoved))
        for _ in 0..<5 {
            try await Task.sleep(for: .milliseconds(100))
            #expect(store.rows.count == 1)
        }
        backend.machines["a"] = moved
        for _ in 0..<20 where store.rows.count != 2 { try await Task.sleep(for: .milliseconds(50)) }
        #expect(store.rows.count == 2)
        #expect(store.rows.allSatisfy { !$0.stale })
    }

    @Test func aFinalCloseForgetsTheMachinesRows() async {
        let a = FakeMachine(hostId: "a", sessions: [session("2", status: "idle", updated: "x", preparing: true)])
        let store = ActivityStore(backend: FakeBackend([a]))
        await store.load()
        await until { store.rows.count == 1 }
        a.end(.known(.hostKeyChanged))
        await until { store.rows.isEmpty }
    }

    @Test func aMachineThatGoesOfflineIsDroppedOnTheNextPoll() async {
        let a = FakeMachine(hostId: "a", sessions: [session("1", status: "idle", updated: "x")])
        let backend = FakeBackend([a])
        let store = ActivityStore(backend: backend)
        await store.load()
        await until { store.rows.count == 1 }
        backend.setOnline("a", false)
        await store.load()
        #expect(store.rows.isEmpty)
        #expect(store.machines == MachineCounts(total: 1, online: 0, unreachable: 0))
    }

    @Test func timestampsWithNanosecondsParse() {
        #expect(Timestamp.parse("2026-12-01T20:54:09.587116918Z") != nil)
        #expect(Timestamp.parse("2026-12-01T20:54:09Z") != nil)
        #expect(Timestamp.parse("2026-12-01T20:54:09.5+01:00") != nil)
        #expect(Timestamp.parse("2026-12-01T20:54:09.587116918Z")! < Timestamp.parse("2026-12-01T20:54:09.6Z")!)
    }

    @Test func timestampsReadWithoutAFormatterAgreeWithOne() throws {
        for text in ["2026-12-01T20:54:09Z", "2026-12-01T20:54:09.587Z", "2026-02-28T23:59:59.5+01:00",
                     "2024-02-29T00:00:00-05:30", "1999-12-31T23:59:59.001Z"] {
            let fast = try #require(Timestamp.fast(text)), formatted = try #require(Timestamp.formatted(text))
            #expect(abs(fast.timeIntervalSince(formatted)) < 0.0005, "\(text)")
        }
        #expect(Timestamp.fast("2026-12-01 20:54:09Z") == nil)
        #expect(Timestamp.fast("2026-13-01T20:54:09Z") == nil)
        #expect(Timestamp.parse("x") == nil)
    }

    @Test func titleFallsBackToBranchThenFolderThenUntitled() {
        #expect(session("1", status: "idle", updated: "x", title: "", cwd: "/a/b").displayTitle == "b")
        #expect(session("1", status: "idle", updated: "x", cwd: "/a/b", preparing: true).displayTitle == "feature/x")
        #expect(session("1", status: "idle", updated: "x", cwd: "/").displayTitle == "Untitled session")
    }
}
