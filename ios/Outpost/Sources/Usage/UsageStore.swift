import Foundation
import Observation
import OutpostModel
import OutpostTransport
import OutpostWire

/// Subscription limits, as the web sidebar reads them: every online machine is asked, since each agent's
/// sign-in lives there, and the same account seen from two machines is shown once.
@MainActor @Observable
final class UsageStore {
    struct Account: Identifiable, Equatable {
        let id: String
        let harness: Harness
        var usage: UsageReadResult
        var machines: [String]
    }

    static let refresh: TimeInterval = 5 * 60

    /// Nil until the machines have answered once.
    private var all: [Account]?
    var accounts: [Account]? { all.map { $0.filter { grok || $0.harness != .grok } } }
    @ObservationIgnored var names: [String: String] = [:]
    var grok = false
    @ObservationIgnored private let transport: Transport
    @ObservationIgnored private var loadedAt: Date?
    @ObservationIgnored private var loop: Task<Void, Never>?

    init(transport: Transport) {
        self.transport = transport
    }

    func start() {
        guard loop == nil else { return }
        loop = Task { [weak self] in
            while !Task.isCancelled {
                let wait = self?.untilDue ?? 0
                if wait > 0 { try? await Task.sleep(for: .seconds(wait)) }
                if Task.isCancelled { return }
                await self?.load()
            }
        }
    }

    func stop() {
        loop?.cancel()
        loop = nil
    }

    private var untilDue: TimeInterval {
        guard let loadedAt else { return 0 }
        return max(0, Self.refresh - Date().timeIntervalSince(loadedAt))
    }

    func load() async {
        defer { loadedAt = Date() }
        guard let hosts = try? await transport.relay.hosts() else {
            if all == nil { all = [] }
            return
        }
        let reads = hosts.enumerated().filter { $0.element.online }.map { index, host in
            Task { await self.read(host, index: index) }
        }
        var answers: [Answer] = []
        for read in reads { if let answer = await read.value { answers.append(answer) } }
        var merged: [Account] = []
        for answer in answers {
            for (harness, profile, usage) in answer.found {
                let machine = profile.map { "\(answer.machine) · \($0)" } ?? answer.machine
                let key = Self.key(harness, usage, hostId: answer.hostId, profile: profile)
                if let i = merged.firstIndex(where: { $0.id == key }) {
                    if (Timestamp.parse(usage.fetchedAt) ?? .distantPast) > (Timestamp.parse(merged[i].usage.fetchedAt) ?? .distantPast) {
                        merged[i].usage = usage
                    }
                    merged[i].machines.append(machine)
                } else {
                    merged.append(Account(id: key, harness: harness, usage: usage, machines: [machine]))
                }
            }
        }
        all = merged.enumerated()
            .sorted { $0.element.harness.rawValue == $1.element.harness.rawValue ? $0.offset < $1.offset
                : $0.element.harness.rawValue < $1.element.harness.rawValue }
            .map(\.element)
    }

    private struct Answer: Sendable {
        let index: Int
        let hostId: String
        let machine: String
        let found: [(Harness, String?, UsageReadResult)]
    }

    private func read(_ host: RelayHost, index: Int) async -> Answer? {
        guard let conn = try? await transport.manager.connect(host.hostId),
              let info = try? await conn.call(HostMethods.hostInfo, NoParams()) else { return nil }
        let machine = names[host.hostId] ?? host.displayName.flatMap { $0.isEmpty ? nil : $0 } ?? info.host?.hostname ?? host.name ?? "Unnamed machine"
        var found: [(Harness, String?, UsageReadResult)] = []
        for harness in Harness.allCases where (harness != .opencode || transport.openCodeOn) && (harness != .pi || transport.piOn) {
            let tool = switch harness {
            case .claude: info.host?.claude
            case .codex: info.host?.codex
            case .gemini: info.host?.antigravity
            case .grok: grok ? info.host?.grok : nil
            case .opencode: info.host?.opencode
            case .pi: info.host?.pi
            }
            guard let tool, !tool.version.isEmpty else { continue }
            let profiles: [String?] = [nil] + (harness == .gemini || harness == .grok || harness == .opencode || harness == .pi ? [] : (tool.profiles ?? []).map { Optional($0) })
            for profile in profiles {
                guard let usage = try? await conn.call(HostMethods.usageRead,
                    HarnessParams(harness: OutpostWire.Harness(rawValue: harness.rawValue), profile: profile),
                    timeout: .seconds(60)), !usage.limits.isEmpty else { continue }
                found.append((harness, profile, usage))
            }
        }
        return Answer(index: index, hostId: host.hostId, machine: machine, found: found)
    }

    nonisolated static func key(_ harness: Harness, _ usage: UsageReadResult, hostId: String, profile: String? = nil) -> String {
        if let key = usage.accountKey, !key.isEmpty { return "\(harness.rawValue)/seat/\(key)" }
        return "\(harness.rawValue)/host/\(hostId)/\(profile ?? "")"
    }

}

/// The web's wording and thresholds for a limit.
enum UsageText {
    static func percent(_ used: Double) -> Double { min(100, max(0, used)) }

    /// The sidebar's rows: Gemini's tightest window per pool, under the pool's name; every limit for the others.
    static func summary(_ account: UsageStore.Account) -> [CatalogLimit] {
        guard account.harness == .gemini else { return account.usage.limits }
        var order: [String] = []
        var tightest: [String: CatalogLimit] = [:]
        for limit in account.usage.limits {
            let name = limit.group ?? ""
            if tightest[name] == nil { order.append(name) }
            if limit.usedPercent >= tightest[name]?.usedPercent ?? -1 { tightest[name] = limit }
        }
        return order.compactMap { name in
            tightest[name].map { var l = $0; if !name.isEmpty { l.label = name }; return l }
        }
    }

    /// Google reports several model pools on one subscription, so its windows carry the pool's name.
    static func label(_ limit: CatalogLimit) -> String {
        guard let group = limit.group, !group.isEmpty else { return limit.label }
        return "\(group) · \(limit.label)"
    }

    enum Level { case normal, warning, danger }

    static func level(_ used: Double) -> Level {
        let p = percent(used)
        return p >= 90 ? .danger : p >= 75 ? .warning : .normal
    }

    /// "resets in 3d 13h"; empty when there is no reset time or it has passed.
    static func resetsIn(_ resetsAt: String?, now: Date) -> String {
        guard let at = resetsAt.flatMap(Timestamp.parse), at > now else { return "" }
        let mins = max(1, Int((at.timeIntervalSince(now) / 60).rounded()))
        if mins < 60 { return "resets in \(mins)m" }
        let hours = mins / 60
        if hours < 24 { return "resets in \(hours)h" + (mins % 60 > 0 ? " \(mins % 60)m" : "") }
        return "resets in \(hours / 24)d" + (hours % 24 > 0 ? " \(hours % 24)h" : "")
    }

    /// "Sun, Dec 6, 06:00 AM", or just the time when it is today.
    static func when(_ resetsAt: String?, now: Date) -> String {
        guard let at = resetsAt.flatMap(Timestamp.parse), at > now else { return "" }
        let time = at.formatted(.dateTime.hour(.twoDigits(amPM: .abbreviated)).minute(.twoDigits))
        if Calendar.current.isDate(at, inSameDayAs: now) { return time }
        return at.formatted(.dateTime.weekday(.abbreviated).month(.abbreviated).day()) + ", " + time
    }
}
