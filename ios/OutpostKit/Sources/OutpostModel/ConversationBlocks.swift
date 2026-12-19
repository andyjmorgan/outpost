import Foundation
import OutpostTransport

/// How the conversation's items become blocks: runs of work within a turn, and everything else on its own.
public enum ConversationBlock: Identifiable, Equatable, Sendable {
    case item(SessionItem)
    case work([SessionItem])

    /// The first item's id: stable as the run grows.
    public var id: String {
        switch self {
        case .item(let i): i.id
        case .work(let items): "work-" + (items.first?.id ?? "")
        }
    }

    public var turnId: String {
        switch self {
        case .item(let i): i.turnId
        case .work(let items): items.first?.turnId ?? ""
        }
    }

    public var items: [SessionItem] {
        switch self {
        case .item(let i): [i]
        case .work(let items): items
        }
    }
}

public struct Conversation: Equatable, Sendable {
    public var blocks: [ConversationBlock]
    /// A sub-agent's own steps, by the parent item they belong to.
    public var children: [String: [SessionItem]]

    static let mechanics: Set<String> = ["reasoning", "command", "file_change", "tool", "web_search", "plan"]

    public init(items: [SessionItem], requests: [String: SessionRequest]) {
        var blocks: [ConversationBlock] = []
        var children: [String: [SessionItem]] = [:]
        let loaded = Set(items.map(\.id))
        for item in items {
            // Agents emit empty replies between tool calls; they're invisible and don't split a run.
            if item.type == "assistant_message", (item.body["text"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                continue
            }
            if item.type == "link", item.body["source"]?.stringValue == "mcp" { continue }
            if let parent = item.parentItemId, loaded.contains(parent) {
                children[parent, default: []].append(item)
                continue
            }
            // A note the agent sent the person is the message, so it stands outside the run.
            let work = OperatorNote.read(item) == nil && AskedQuestion.read(item) == nil && (Self.mechanics.contains(item.type) || (item.type == "request" && {
                // A request not known yet counts as pending: still waiting, never folded.
                guard let id = item.body["requestId"]?.stringValue, let r = requests[id] else { return false }
                return r.status != "pending"
            }()))
            if work, case .work(var run)? = blocks.last, run.first?.turnId == item.turnId {
                run.append(item)
                blocks[blocks.count - 1] = .work(run)
            } else {
                blocks.append(work ? .work([item]) : .item(item))
            }
        }
        self.blocks = blocks
        self.children = children
    }

    /// The block closes its turn: the next block, if any, is another turn's.
    public func closesTurn(at index: Int) -> Bool {
        index == blocks.count - 1 || blocks[index + 1].turnId != blocks[index].turnId
    }
}

/// A run's one-line summary in quiet mode.
public struct RunSummary: Equatable, Sendable {
    public var live: Bool
    public var title: String
    public var steps: String
    public var failed: Int

    /// `working` = the block's turn is running or starting and this is its latest block.
    public init(_ items: [SessionItem], working: Bool, now: Date = Date()) {
        live = working || items.contains { $0.status == "running" }
        let start = items.first.flatMap { Timestamp.parse($0.startedAt) }
        let end: Date? = live ? now : items.last.flatMap { Timestamp.parse($0.endedAt ?? $0.startedAt) }
        var took = ""
        if let start, let end, end.timeIntervalSince(start) >= 1 {
            took = " for " + Self.clock(end.timeIntervalSince(start) * 1000)
        }
        title = (live ? "Working" : "Worked") + took
        let nonRequests = items.filter { $0.type != "request" }.count
        let n = nonRequests == 0 ? items.count : nonRequests
        steps = n == 1 ? "1 step" : "\(n) steps"
        failed = items.filter { $0.status == "failed" }.count
    }

    /// 48s, 1m 8s, 2m 0s, 1h 0m. No days, no padding, not localised.
    public static func clock(_ ms: Double) -> String {
        let s = max(0, Int((ms / 1000).rounded()))
        if s < 60 { return "\(s)s" }
        let m = s / 60
        if m < 60 { return "\(m)m \(s % 60)s" }
        return "\(m / 60)h \(m % 60)m"
    }
}

/// The replies a session can be forked from: web/src/outpost/sessions.ts forkPoints.
public enum ForkPoints {
    public static func of(_ state: SessionState) -> Set<String> {
        guard let session = state.session else { return [] }
        var lastReply: [String: String] = [:]
        for item in state.items where item.type == "assistant_message" && item.parentItemId == nil && item.status == "completed"
            && !(item.body["text"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            lastReply[item.turnId] = item.id
        }
        var points: Set<String> = []
        let ended: Set<TurnStatus> = ["completed", "interrupted", "failed"]
        if session.harness == "codex" {
            for (turnId, itemId) in lastReply {
                if let turn = state.turns[turnId], ended.contains(turn.status), turn.nativeId != nil { points.insert(itemId) }
            }
        }
        if ["idle", "failed"].contains(session.status),
           let newest = state.turns.values.filter({ $0.status != "queued" }).max(by: { $0.ordinal < $1.ordinal }),
           ended.contains(newest.status), let itemId = lastReply[newest.id] {
            points.insert(itemId)
        }
        return points
    }

    /// "<title> (fork)", then "(fork 2)", "(fork 3)"…
    public static func name(for title: String) -> String {
        if let match = title.wholeMatch(of: /(.*) \(fork(?: (\d+))?\)/) {
            let n = match.2.flatMap { Int($0) } ?? 1
            return "\(match.1) (fork \(n + 1))"
        }
        return "\(title) (fork)"
    }
}
