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
        let usage: UsageReadResult
        var machines: [String]
    }

    static let refresh: TimeInterval = 5 * 60

    /// Nil until the machines have answered once.
    private(set) var accounts: [Account]?
    @ObservationIgnored var names: [String: String] = [:]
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
            if accounts == nil { accounts = [] }
            return
        }
        let answers = await withTaskGroup(of: Answer?.self) { group in
            for (index, host) in hosts.enumerated() where host.online {
                group.addTask { await self.read(host, index: index) }
            }
            var all: [Answer] = []
            for await answer in group { if let answer { all.append(answer) } }
            return all.sorted { $0.index < $1.index }
        }
        var merged: [Account] = []
        for answer in answers {
            let machine = answer.machine
            for (harness, usage) in answer.found {
                if let i = merged.firstIndex(where: { Self.sameAccount(harness, usage, $0) }) {
                    merged[i].machines.append(machine)
                } else {
                    merged.append(Account(id: Self.fingerprint(harness, usage), harness: harness, usage: usage, machines: [machine]))
                }
            }
        }
        accounts = merged.enumerated()
            .sorted { $0.element.harness.rawValue == $1.element.harness.rawValue ? $0.offset < $1.offset
                : $0.element.harness.rawValue < $1.element.harness.rawValue }
            .map(\.element)
    }

    private struct Answer: Sendable {
        let index: Int
        let machine: String
        let found: [(Harness, UsageReadResult)]
    }

    private func read(_ host: RelayHost, index: Int) async -> Answer? {
        guard let conn = try? await transport.manager.connect(host.hostId),
              let info = try? await conn.call(HostMethods.hostInfo, NoParams()) else { return nil }
        let machine = names[host.hostId] ?? host.displayName.flatMap { $0.isEmpty ? nil : $0 } ?? info.host?.hostname ?? host.name ?? "Unnamed machine"
        var found: [(Harness, UsageReadResult)] = []
        for harness in [Harness.claude, .codex] {
            guard let tool = harness == .claude ? info.host?.claude : info.host?.codex, !tool.version.isEmpty,
                  let usage = try? await conn.call(HostMethods.usageRead,
                                                   HarnessParams(harness: OutpostWire.Harness(rawValue: harness.rawValue)),
                                                   timeout: .seconds(60)),
                  !usage.limits.isEmpty else { continue }
            found.append((harness, usage))
        }
        return Answer(index: index, machine: machine, found: found)
    }

    nonisolated static func fingerprint(_ harness: Harness, _ usage: UsageReadResult) -> String {
        ([harness.rawValue, usage.plan ?? ""] + usage.limits.map { "\($0.id)@\($0.resetsAt ?? "")" }).joined(separator: "|")
    }

    /// The provider works a reset out afresh on each ask, so two machines can be a second or so apart on the same window.
    nonisolated static let sameReset: TimeInterval = 5 * 60

    nonisolated static func sameAccount(_ harness: Harness, _ usage: UsageReadResult, _ account: Account) -> Bool {
        let a = account.usage.plan ?? "", b = usage.plan ?? ""
        guard account.harness == harness, a.isEmpty || b.isEmpty || a == b,
              account.usage.limits.count == usage.limits.count else { return false }
        return zip(usage.limits, account.usage.limits).allSatisfy { l, o in
            guard l.id == o.id else { return false }
            switch (l.resetsAt.flatMap(Timestamp.parse), o.resetsAt.flatMap(Timestamp.parse)) {
            case (nil, nil): return true
            case let (x?, y?): return abs(x.timeIntervalSince(y)) < sameReset
            default: return false
            }
        }
    }
}

/// The web's wording and thresholds for a limit.
enum UsageText {
    static func percent(_ used: Double) -> Double { min(100, max(0, used)) }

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
