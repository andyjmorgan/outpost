import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport

struct MetricsFormatTests {
    static let gib: Double = 1_073_741_824
    static let mib: Double = 1_048_576
    static let byteCases: [(Double, String)] = [
        (512, "512 B"), (3.4 * gib, "3.4 GiB"), (89.2 * mib, "89.2 MiB"), (662 * mib, "662 MiB"),
        (1.7 * gib, "1.7 GiB"), (0, "0 B"), (1023, "1023 B"), (1024, "1.0 KiB"),
    ]
    static let usageCases: [(Double, Double, String)] = [
        (19.3 * gib, 62.6 * gib, "19.3 of 62.6 GiB"), (523 * gib, 935 * gib, "523 of 935 GiB"),
        (0.2 * gib, 1.9 * gib, "0.2 of 1.9 GiB"), (0, gib, "0.0 of 1.0 GiB"),
    ]
    static let shortCases: [(Double, String)] = [
        (0, "0"), (512, "512"), (999, "999"), (1000, "1.0K"), (23.7 * 1024, "23.7K"), (361 * 1024, "361K"),
        (1_048_576, "1.0M"), (-5, "0"),
    ]

    @Test(arguments: byteCases)
    func bytes(_ n: Double, _ text: String) {
        #expect(MetricsFormat.bytes(n) == text)
    }

    @Test(arguments: usageCases)
    func usage(_ used: Double, _ total: Double, _ text: String) {
        #expect(MetricsFormat.usage(used, of: total) == text)
    }

    @Test func rates() {
        #expect(MetricsFormat.rate(39.8 * 1024) == "39.8 KiB/s")
        #expect(MetricsFormat.rate(874 * 1024) == "874 KiB/s")
        #expect(MetricsFormat.rate(0) == "0 B/s")
    }

    @Test(arguments: shortCases)
    func rateShort(_ n: Double, _ text: String) {
        #expect(MetricsFormat.rateShort(n) == text)
    }

    @Test func percentAndAgo() {
        #expect(MetricsFormat.percent(84.6) == "85%")
        #expect(MetricsFormat.percent(519.2) == "519%")
        #expect(MetricsFormat.percent(0.5) == "1%")
        #expect(MetricsFormat.ago(1400) == "now")
        #expect(MetricsFormat.ago(45_000) == "45s ago")
        #expect(MetricsFormat.ago(114_000) == "1m 54s ago")
        #expect(MetricsFormat.ago(-3000) == "now")
        #expect(MetricsFormat.fixed(26.4199, 2) == "26.42")
        #expect(MetricsFormat.count(1204) == "1,204")
    }
}

struct MetricsReadingTests {
    static func sample(at: String, idle: Double = 15, rx: Double = 0, tx: Double = 0, extra: [String: JSONValue] = [:]) -> JSONValue {
        var object: [String: JSONValue] = [
            "at": .string(at),
            "cpu": ["idle": .number(idle), "user": 69, "system": 11, "iowait": 0, "cores": [4, 50]],
            "memory": ["total": 1000, "used": 310, "cached": 100, "buffers": 20, "swapTotal": 0, "swapUsed": 0],
            "load": [.number(26.42), .number(14.17), .number(7.15)],
            "processes": 780,
            "net": [["iface": "lo", "rxBytes": 9999, "txBytes": 9999], ["iface": "eth0", "rxBytes": .number(rx), "txBytes": .number(tx)]],
            "disks": [["mount": "/", "fs": "ext4", "total": 100, "used": 56], ["mount": "", "total": 5], ["mount": "/z", "total": 0]],
            "top": [["pid": 1, "name": "node", "user": "dev", "cpu": 519, "rss": 1000], ["pid": 2]],
        ]
        for (k, v) in extra { object[k] = v }
        return .object(object)
    }

    @Test func parsesASample() {
        let r = MetricsReading(Self.sample(at: "2026-12-01T20:30:46.123456789Z"))
        #expect(r.t.rounded(.down) == Timestamp.parse("2026-12-01T20:30:46.123Z")!.timeIntervalSince1970 * 1000)
        #expect(r.cpu == 85)
        #expect(r.cores == [96, 50])
        #expect(r.memCached == 120)
        #expect(r.memoryPercent == 31)
        #expect(r.swapPercent == nil)
        #expect(r.load == [26.42, 14.17, 7.15])
        #expect(r.net.map(\.iface) == ["eth0"])
        #expect(r.disks.map(\.mount) == ["/"])
        #expect(r.top.map(\.name) == ["node"])
    }

    @Test func unmeasuredAndMistyped() {
        let r = MetricsReading(["at": "nope", "cpu": ["idle": 0, "user": 0], "memory": ["total": "big"], "load": [1],
                                "net": [["iface": "lo0", "rxBytes": 1]]],
                               received: Date(timeIntervalSince1970: 5))
        #expect(r.t == 5000)
        #expect(r.cpu == nil && r.user == nil && r.cores.isEmpty)
        #expect(r.memTotal == nil && r.memCached == nil)
        #expect(r.load == [1, nil, nil])
        #expect(r.net.map(\.iface) == ["lo0"])
    }

    @Test func cpuWithoutIdle() {
        let r = MetricsReading(["cpu": ["user": 30, "system": 90]])
        #expect(r.cpu == 100)
    }
}

struct MetricsWindowTests {
    func reading(_ seconds: Double, rx: Double = 0, tx: Double = 0) -> MetricsReading {
        let at = ISO8601DateFormatter().string(from: Date(timeIntervalSince1970: 1_800_000_000 + seconds))
        return MetricsReading(MetricsReadingTests.sample(at: at, rx: rx, tx: tx))
    }

    @Test func appendDropsRepeatsAndOld() {
        var w: [MetricsReading] = []
        w = MetricsWindow.append(w, reading(0))
        w = MetricsWindow.append(w, reading(0))
        w = MetricsWindow.append(w, reading(3))
        #expect(w.count == 2)
        w = MetricsWindow.append(w, reading(302))
        #expect(w.map { $0.t } == [reading(3).t, reading(302).t])
    }

    @Test func historyGoesInFront() {
        let live = [reading(300), reading(303)]
        let history = [reading(-10), reading(5), reading(200), reading(301)]
        let merged = MetricsWindow.merge(live, history: history)
        #expect(merged.map { $0.t } == [reading(5), reading(200), reading(300), reading(303)].map { $0.t })
        #expect(MetricsWindow.merge([], history: history).count == 3)
    }

    @Test func rates() {
        let w = [reading(0, rx: 1000, tx: 0), reading(2, rx: 5000, tx: 100), reading(4, rx: 10, tx: 300)]
        let (down, up) = MetricsWindow.netRates(w)
        #expect(down == [nil, 2000, 0])
        #expect(up == [nil, 50, 100])
        #expect(MetricsWindow.peak(down) == 2000)
        #expect(MetricsWindow.peak([nil]) == nil)
    }
}

struct MachineTextTests {
    func host(_ id: String, os: String? = "linux", arch: String? = "amd64", agent: String? = "v0.1.412", online: Bool = true) -> RelayHost {
        RelayHost(hostId: id, name: nil, os: os, arch: arch, agentVersion: agent, enrolledAt: "2026-12-01T00:00:00Z",
                  online: online, connectedAt: nil, hostKey: nil)
    }

    @Test func words() {
        #expect(MachineText.subtitle(host("a")) == "Linux · amd64 · agent v0.1.412")
        #expect(MachineText.subtitle(host("a", os: nil, agent: nil)) == "—")
        #expect(MachineText.system(os: "darwin", arch: nil) == "macOS")
        #expect(MachineText.system(os: "freebsd", arch: "riscv64") == "freebsd · riscv64")
        #expect(MachineText.summary(online: 1, total: 2) == "1 of 2 online")
        #expect(MachineText.summary(online: 0, total: 0) == "No machines")
        #expect(MachineText.sessions(1) == "1 session")
        #expect(MachineText.sessions(0) == "0 sessions")
        #expect(MachineText.cleanVersion("2.1.300 (Claude Code)") == "2.1.300")
        #expect(MachineText.cleanVersion("codex-cli 0.172.0") == "0.172.0")
        #expect(MachineText.installCommand(server: URL(string: "https://outpost.example.com/")!)
                == "curl -fsSL https://outpost.example.com/install.sh | sh")
    }

    @Test func sortAndAdded() {
        let hosts = [host("b", online: false), host("c"), host("a")]
        #expect(MachineText.sorted(hosts, online: \.online, name: \.hostId).map(\.hostId) == ["a", "c", "b"])
        #expect(MachineText.added(previous: nil, now: hosts).isEmpty)
        #expect(MachineText.added(previous: ["a", "b"], now: hosts).map(\.hostId) == ["c"])
    }

    @Test func localNames() {
        let defaults = UserDefaults(suiteName: "machine-names-\(UUID())")!
        let names = MachineNames(defaults: defaults)
        names.set("  garage  ", for: "a")
        #expect(names.name("a") == "garage")
        names.set("", for: "a")
        #expect(names.name("a") == nil)
    }
}

@MainActor
struct HostMetricsStoreTests {
    @Test func subscribesAndGoesLive() async throws {
        let machine = MetricsMachine()
        let store = HostMetricsStore()
        store.start(machine)
        #expect(store.status == .waiting)
        try await waitUntil { machine.subscribed }
        machine.push(MetricsReadingTests.sample(at: "2026-12-01T20:30:46Z"))
        try await waitUntil { store.status == .live }
        #expect(store.readings.count == 2)
        store.stop()
        #expect(store.status == .offline && store.readings.isEmpty)
        try await waitUntil { machine.unsubscribed == ["sub-1"] }
    }

    @Test func oldAgentIsUnavailable() async throws {
        let machine = MetricsMachine()
        machine.missing = true
        let store = HostMetricsStore()
        store.start(machine)
        try await waitUntil { store.status == .unavailable }
        store.stop()
    }

    func waitUntil(_ condition: @MainActor () -> Bool) async throws {
        for _ in 0..<200 {
            if condition() { return }
            try await Task.sleep(for: .milliseconds(10))
        }
        Issue.record("timed out")
    }
}

final class MetricsMachine: HostConnection, @unchecked Sendable {
    let hostId = "m"
    private let lock = NSLock()
    private var continuations: [AsyncStream<JSONValue>.Continuation] = []
    private var _subscribed = false
    private var _unsubscribed: [String] = []
    var missing = false

    var subscribed: Bool { lock.withLock { _subscribed } }
    var unsubscribed: [String] { lock.withLock { _unsubscribed } }

    func call(_ method: String, _ params: JSONValue?, timeout: Duration) async throws -> JSONValue {
        switch method {
        case "host.metrics.history":
            return ["samples": [MetricsReadingTests.sample(at: "2026-12-01T20:30:40Z")]]
        case "host.metrics.subscribe":
            if missing { throw RpcError(code: -32601, message: "no", data: nil) }
            lock.withLock { _subscribed = true }
            return ["subscriptionId": "sub-1", "intervalSeconds": 3]
        case "host.metrics.unsubscribe":
            lock.withLock { _unsubscribed.append(params?["subscriptionId"]?.stringValue ?? "") }
            return ["ok": true]
        default:
            return .object([:])
        }
    }

    func notifications(_ method: String) async -> AsyncStream<JSONValue> {
        let (stream, continuation) = AsyncStream<JSONValue>.makeStream()
        lock.withLock { continuations.append(continuation) }
        return stream
    }

    func push(_ value: JSONValue) { lock.withLock { continuations }.forEach { $0.yield(value) } }
    func notify(_ method: String, _ params: JSONValue?) async {}
    func close() async {}
    func waitForClose() async -> CloseReason { .known(.localClose) }
    var closeReason: CloseReason? { nil }
}
