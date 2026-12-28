import Foundation
import OutpostTransport

/// One background command or subagent, with the session and machine it belongs to.
public struct BackgroundWorkItem: Identifiable, Equatable, Sendable {
    public var hostId: String
    public var machine: String
    public var sessionId: String
    public var sessionTitle: String
    /// A named agent's permanent session opens as its chat, not as a session.
    public var agent: Bool
    public var task: SessionBackgroundTask
    /// Still listed by the harness; otherwise one of the session's recent tasks.
    public var running: Bool

    public var id: String { "\(hostId)/\(sessionId)/\(task.id)" }
    public var subagent: Bool { task.kind == "subagent" }
    public var started: Date? { task.startedAt.flatMap(Timestamp.parse) }
    public var ended: Date? { task.endedAt.flatMap(Timestamp.parse) }

    /// The session, and for a subagent the kind of agent it is.
    public var subtitle: String {
        [sessionTitle, subagent ? task.agentType : nil].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// What it is doing now: a command's latest line, a subagent's last tool and how many it has used. An ended
    /// command shows its exit code when that is not zero.
    public var detail: String? {
        if !running {
            if let code = task.exitCode, code != 0 { return "exit \(code)" }
            return nil
        }
        if subagent {
            let tools = task.tools.map { $0 == 1 ? "1 tool" : "\($0) tools" }
            let parts = [task.lastTool, tools].compactMap { $0 }.filter { !$0.isEmpty }
            return parts.isEmpty ? nil : parts.joined(separator: " · ")
        }
        let line = task.output?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return line.isEmpty ? nil : line
    }

    /// How long it has run, or ran. Nil when the start, or for an ended task its end, is not known: an
    /// `unknown` task has no end, so no duration is shown for it.
    public func elapsed(now: Date) -> TimeInterval? {
        guard let started else { return nil }
        if running { return max(0, now.timeIntervalSince(started)) }
        return ended.map { max(0, $0.timeIntervalSince(started)) }
    }

    /// The status as a word. Only the harness's own word says how a task ended.
    public var word: String {
        switch task.status {
        case .running: "Running"
        case .completed: "Done"
        case .failed: "Failed"
        case .stopped: "Stopped"
        case .unknown, .unrecognized: "Outcome unknown"
        case nil: running ? "Running" : "Outcome unknown"
        }
    }
}

/// One machine's running work.
public struct BackgroundWorkMachine: Identifiable, Equatable, Sendable {
    public var hostId: String
    public var machine: String
    public var items: [BackgroundWorkItem]
    public var id: String { hostId }
}

/// Everything running in the background across the account's machines, and what ended recently.
public struct BackgroundWork: Equatable, Sendable {
    /// Machines by name; within one, the longest running first.
    public var machines: [BackgroundWorkMachine]
    /// Ended commands, newest first, at most `recentLimit`.
    public var recent: [BackgroundWorkItem]

    public static let recentLimit = 12

    public var running: Int { machines.reduce(0) { $0 + $1.items.count } }
    public var isEmpty: Bool { running == 0 }

    public func item(_ id: String) -> BackgroundWorkItem? {
        machines.lazy.flatMap(\.items).first { $0.id == id } ?? recent.first { $0.id == id }
    }

    /// The strip's words: "5 in the background" and "3 machines".
    public var summary: (count: String, machines: String) {
        let n = machines.count
        return ("\(running) in the background", n == 1 ? "1 machine" : "\(n) machines")
    }

    /// Completed sessions and machines whose connection dropped are left out: what they list may not be running.
    public init(rows: [ActivityRow]) {
        var byHost: [String: BackgroundWorkMachine] = [:]
        var recent: [BackgroundWorkItem] = []
        for row in rows where row.session.archivedAt == nil && !row.stale {
            let s = row.session
            func item(_ task: SessionBackgroundTask, running: Bool) -> BackgroundWorkItem {
                BackgroundWorkItem(hostId: row.hostId, machine: row.machine, sessionId: s.id, sessionTitle: row.title,
                                   agent: s.agent != nil, task: task, running: running)
            }
            for task in s.backgroundTasks {
                byHost[row.hostId, default: BackgroundWorkMachine(hostId: row.hostId, machine: row.machine, items: [])]
                    .items.append(item(task, running: true))
            }
            recent += (s.recentTasks ?? []).map { item($0, running: false) }
        }
        machines = byHost.values.map { m in
            var m = m
            m.items.sort(by: Self.longestFirst)
            return m
        }
        .sorted { a, b in
            let order = a.machine.localizedStandardCompare(b.machine)
            return order == .orderedSame ? a.hostId < b.hostId : order == .orderedAscending
        }
        self.recent = Array(recent.sorted(by: Self.newestEnded).prefix(Self.recentLimit))
    }

    public init(machines: [BackgroundWorkMachine], recent: [BackgroundWorkItem]) {
        self.machines = machines
        self.recent = recent
    }

    /// Earliest start first; a task with no start goes last. Ties keep a stable order by id.
    static func longestFirst(_ a: BackgroundWorkItem, _ b: BackgroundWorkItem) -> Bool {
        switch (a.started, b.started) {
        case let (x?, y?) where x != y: x < y
        case (_?, nil): true
        case (nil, _?): false
        default: a.id < b.id
        }
    }

    /// Latest end first; an ended task with no end (outcome unknown) is ordered by its start.
    static func newestEnded(_ a: BackgroundWorkItem, _ b: BackgroundWorkItem) -> Bool {
        let x = a.ended ?? a.started, y = b.ended ?? b.started
        switch (x, y) {
        case let (x?, y?) where x != y: return x > y
        case (_?, nil): return true
        case (nil, _?): return false
        default: return a.id < b.id
        }
    }
}
