import Foundation
import Observation
import OutpostTransport

/// One metrics sample, parsed leniently: a missing or mistyped field is nil or empty, never a failure.
public struct MetricsReading: Equatable, Sendable {
    public struct Net: Equatable, Sendable {
        public var iface: String
        public var rx: Double
        public var tx: Double
    }

    public struct Disk: Equatable, Sendable {
        public var mount: String
        public var fs: String
        public var total: Double
        public var used: Double

        public init(mount: String, fs: String, total: Double, used: Double) {
            self.mount = mount
            self.fs = fs
            self.total = total
            self.used = used
        }
    }

    public struct Process: Equatable, Sendable {
        public var pid: Int
        public var name: String
        public var user: String
        public var cpu: Double
        public var rss: Double

        public init(pid: Int, name: String, user: String, cpu: Double, rss: Double) {
            self.pid = pid
            self.name = name
            self.user = user
            self.cpu = cpu
            self.rss = rss
        }
    }

    /// Milliseconds since 1970.
    public var t: Double
    public var cpu: Double?
    public var user: Double?
    public var system: Double?
    public var iowait: Double?
    /// Per core, percent in use.
    public var cores: [Double]
    public var memTotal: Double?
    public var memUsed: Double?
    public var memCached: Double?
    public var swapTotal: Double?
    public var swapUsed: Double?
    /// 1, 5 and 15 minute averages.
    public var load: [Double?]
    public var uptimeSeconds: Double?
    public var processes: Double?
    public var net: [Net]
    public var disks: [Disk]
    public var top: [Process]

    static let virtualInterface = try! NSRegularExpression(
        pattern: "^(lo|veth|docker|br-|virbr|bridge|cni|flannel|cali|kube|lxc|lxd|tap|tun|vnet|utun|awdl|llw|anpi|gif|stf|tailscale|wg|zt)")

    public init(_ raw: JSONValue, received: Date = Date()) {
        func num(_ v: JSONValue?) -> Double? {
            if case .number(let n)? = v, n.isFinite { n } else { nil }
        }
        func str(_ v: JSONValue?) -> String { v?.stringValue ?? "" }
        func list(_ v: JSONValue?) -> [JSONValue] {
            if case .array(let a)? = v { a } else { [] }
        }
        func pct(_ v: Double) -> Double { min(100, max(0, v)) }

        let cpu = raw["cpu"], mem = raw["memory"]
        let idle = num(cpu?["idle"]), user = num(cpu?["user"]), system = num(cpu?["system"]), iowait = num(cpu?["iowait"])
        // A first sample taken before the agent has a delta reports every share as zero.
        let measured = (idle ?? 0) + (user ?? 0) + (system ?? 0) + (iowait ?? 0) > 0
        t = Timestamp.parse(str(raw["at"])).map { $0.timeIntervalSince1970 * 1000 } ?? received.timeIntervalSince1970 * 1000
        self.cpu = !measured ? nil : idle.map { pct(100 - $0) } ?? pct((user ?? 0) + (system ?? 0) + (iowait ?? 0))
        self.user = measured ? user : nil
        self.system = measured ? system : nil
        self.iowait = measured ? iowait : nil
        cores = measured ? list(cpu?["cores"]).compactMap(num).map { pct(100 - $0) } : []
        memTotal = num(mem?["total"])
        memUsed = num(mem?["used"])
        let cached = num(mem?["cached"]), buffers = num(mem?["buffers"])
        memCached = cached == nil && buffers == nil ? nil : (cached ?? 0) + (buffers ?? 0)
        swapTotal = num(mem?["swapTotal"])
        swapUsed = num(mem?["swapUsed"])
        let loads = list(raw["load"])
        load = (0..<3).map { $0 < loads.count ? num(loads[$0]) : nil }
        uptimeSeconds = num(raw["uptimeSeconds"])
        processes = num(raw["processes"])
        let ifaces = list(raw["net"]).map { Net(iface: str($0["iface"]), rx: num($0["rxBytes"]) ?? 0, tx: num($0["txBytes"]) ?? 0) }
            .filter { !$0.iface.isEmpty }
        let physical = ifaces.filter {
            Self.virtualInterface.firstMatch(in: $0.iface, range: NSRange($0.iface.startIndex..., in: $0.iface)) == nil
        }
        net = physical.isEmpty ? ifaces : physical
        disks = list(raw["disks"]).map { Disk(mount: str($0["mount"]), fs: str($0["fs"]), total: num($0["total"]) ?? 0, used: num($0["used"]) ?? 0) }
            .filter { !$0.mount.isEmpty && $0.total > 0 }
        top = list(raw["top"]).map {
            Process(pid: Int(num($0["pid"]) ?? 0), name: str($0["name"]), user: str($0["user"]), cpu: num($0["cpu"]) ?? 0, rss: num($0["rss"]) ?? 0)
        }
        .filter { !$0.name.isEmpty }
    }

    public var memoryPercent: Double? { Self.share(memUsed, memTotal) }
    public var swapPercent: Double? { Self.share(swapUsed, swapTotal) }

    public static func share(_ part: Double?, _ total: Double?) -> Double? {
        guard let part, let total, total != 0 else { return nil }
        return 100 * part / total
    }
}

public enum MetricsStatus: Equatable, Sendable {
    case offline, waiting, live, unavailable

    /// The line above the tiles; nil when live.
    public var note: String? {
        switch self {
        case .live: nil
        case .waiting: "Waiting for the first reading…"
        case .offline: "Charts appear when this machine is connected."
        case .unavailable: "The Outpost agent on this machine is too old to report performance. Update it to see charts here."
        }
    }
}

/// The rolling five-minute window of readings, oldest first.
public enum MetricsWindow {
    public static let windowMs: Double = 300_000

    /// A sample at or before the newest is a repeat from another subscriber on the shared connection.
    public static func append(_ readings: [MetricsReading], _ next: MetricsReading) -> [MetricsReading] {
        if let last = readings.last, next.t <= last.t { return readings }
        let from = next.t - windowMs
        return readings.filter { $0.t >= from } + [next]
    }

    /// History goes in front of what live samples already brought.
    public static func merge(_ readings: [MetricsReading], history: [MetricsReading]) -> [MetricsReading] {
        guard let newest = readings.last?.t ?? history.last?.t else { return readings }
        let first = readings.first?.t ?? .infinity
        let from = newest - windowMs
        return history.filter { $0.t >= from && $0.t < first } + readings
    }

    /// Bytes per second down and up at each reading; nil where there is no earlier reading to compare.
    public static func netRates(_ readings: [MetricsReading]) -> (down: [Double?], up: [Double?]) {
        var down: [Double?] = [], up: [Double?] = []
        for (i, cur) in readings.enumerated() {
            guard i > 0 else { down.append(nil); up.append(nil); continue }
            let prev = readings[i - 1]
            let dt = (cur.t - prev.t) / 1000
            guard dt > 0, !cur.net.isEmpty else { down.append(nil); up.append(nil); continue }
            var rx = 0.0, tx = 0.0
            for n in cur.net {
                guard let before = prev.net.first(where: { $0.iface == n.iface }) else { continue }
                rx += max(0, n.rx - before.rx)
                tx += max(0, n.tx - before.tx)
            }
            down.append(rx / dt)
            up.append(tx / dt)
        }
        return (down, up)
    }

    public static func peak(_ values: [Double?]) -> Double? {
        values.compactMap { $0 }.max()
    }
}

/// The web's number formats (web/src/machine/format.ts). Binary units, `.` always, no grouping.
public enum MetricsFormat {
    static let units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"]

    static func unit(for n: Double) -> Int {
        var unit = 0, v = abs(n)
        while v >= 1024 && unit < units.count - 1 {
            v /= 1024
            unit += 1
        }
        return unit
    }

    static func inUnit(_ n: Double, _ unit: Int) -> String {
        let v = n / pow(1024, Double(unit))
        return unit == 0 ? String(round(v)) : fixed(v, v >= 100 ? 0 : 1)
    }

    /// JavaScript's `toFixed`.
    public static func fixed(_ v: Double, _ digits: Int) -> String {
        String(format: "%.\(digits)f", locale: Locale(identifier: "en_US_POSIX"), v)
    }

    /// JavaScript's `Math.round`: half up.
    public static func round(_ v: Double) -> Int { Int((v + 0.5).rounded(.down)) }

    public static func bytes(_ n: Double) -> String {
        let u = unit(for: n)
        return "\(inUnit(n, u)) \(units[u])"
    }

    public static func usage(_ used: Double, of total: Double) -> String {
        let u = unit(for: total)
        return "\(inUnit(used, u)) of \(inUnit(total, u)) \(units[u])"
    }

    public static func rate(_ bytesPerSecond: Double) -> String { bytes(bytesPerSecond) + "/s" }

    public static func percent(_ v: Double) -> String { "\(round(v))%" }

    /// As few characters as will do, for a headline: "5.7K", "12M", "0". Steps at 1000 but divides by 1024.
    public static func rateShort(_ bytesPerSecond: Double) -> String {
        let letters = ["", "K", "M", "G", "T"]
        var v = max(0, bytesPerSecond), u = 0
        while v >= 1000 && u < letters.count - 1 {
            v /= 1024
            u += 1
        }
        return (v >= 100 || u == 0 ? String(round(v)) : fixed(v, 1)) + letters[u]
    }

    public static func ago(_ ms: Double) -> String {
        let s = max(0, round(ms / 1000))
        if s < 2 { return "now" }
        return s < 60 ? "\(s)s ago" : "\(s / 60)m \(s % 60)s ago"
    }

    public static func count(_ n: Int) -> String {
        n.formatted(.number.grouping(.automatic).locale(Locale(identifier: "en_US")))
    }
}

/// Live samples from one machine: history first, then a notification every few seconds, kept for five minutes.
@MainActor @Observable
public final class HostMetricsStore {
    public private(set) var status: MetricsStatus = .offline
    public private(set) var readings: [MetricsReading] = []

    @ObservationIgnored private var tasks: [Task<Void, Never>] = []
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var subscription: (conn: HostConnection, id: String)?

    static let methodNotFound = -32601

    public init() {}

    /// Restarts from scratch on this connection.
    public func start(_ conn: HostConnection, intervalSeconds: Int = 3) {
        stop()
        generation += 1
        let token = generation
        status = .waiting
        readings = []
        tasks.append(Task { [weak self] in
            let stream = await conn.notifications("host.metrics")
            let history = Task { [weak self] in await self?.loadHistory(conn, token) }
            let subscribe = Task { [weak self] in await self?.subscribe(conn, token, intervalSeconds) }
            for await raw in stream {
                guard let self, self.generation == token, self.status != .unavailable else { continue }
                self.readings = MetricsWindow.append(self.readings, MetricsReading(raw))
                self.status = .live
            }
            history.cancel()
            subscribe.cancel()
        })
    }

    private func loadHistory(_ conn: HostConnection, _ token: Int) async {
        guard let result = try? await conn.call("host.metrics.history", nil, timeout: .seconds(30)),
              case .array(let samples)? = result["samples"], generation == token, status != .unavailable else { return }
        readings = MetricsWindow.merge(readings, history: samples.map { MetricsReading($0) })
    }

    private func subscribe(_ conn: HostConnection, _ token: Int, _ interval: Int) async {
        do {
            let result = try await conn.call("host.metrics.subscribe", .object(["intervalSeconds": .number(Double(interval))]),
                                             timeout: .seconds(30))
            guard let id = result["subscriptionId"]?.stringValue else { return }
            if generation == token {
                subscription = (conn, id)
            } else {
                // The machine must not keep sampling for a screen that has gone.
                _ = try? await conn.call("host.metrics.unsubscribe", .object(["subscriptionId": .string(id)]), timeout: .seconds(10))
            }
        } catch let error as RpcError where error.code == Self.methodNotFound {
            guard generation == token else { return }
            status = .unavailable
            readings = []
        } catch {}
    }

    /// Unsubscribes and goes back to offline with nothing held.
    public func stop() {
        generation += 1
        tasks.forEach { $0.cancel() }
        tasks = []
        if let (conn, id) = subscription {
            Task { _ = try? await conn.call("host.metrics.unsubscribe", .object(["subscriptionId": .string(id)]), timeout: .seconds(10)) }
        }
        subscription = nil
        status = .offline
        readings = []
    }

    /// For previews and the gallery.
    public func show(_ readings: [MetricsReading], status: MetricsStatus) {
        stop()
        self.readings = readings
        self.status = status
    }
}
