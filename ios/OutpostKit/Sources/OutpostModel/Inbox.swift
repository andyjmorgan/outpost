import Foundation
import OutpostTransport

/// One durable agent note and the machine that keeps it.
public struct InboxEntry: Identifiable, Equatable, Sendable {
    public var hostId: String
    public var machine: String
    public var note: InboxNote

    public init(hostId: String, machine: String, note: InboxNote) {
        self.hostId = hostId
        self.machine = machine
        self.note = note
    }

    /// Note ids are unique per machine only.
    public var id: String { "\(hostId)\n\(note.id)" }
    public var unread: Bool { note.readAt == nil }
    public var reminder: Bool { note.reason == .reminder }
}

/// The Inbox: agent notifications, review notes and fired reminders on every online machine. A port of
/// web/src/session/inbox.ts and web/src/outpost/inbox.ts.
public enum Inbox {
    /// Read notes stay this long before they leave the Inbox.
    public static let readRetention: TimeInterval = 7 * 24 * 3600

    public static func visible(_ note: InboxNote, now: Date = Date()) -> Bool {
        guard let readAt = note.readAt, let at = Timestamp.parse(readAt) else { return true }
        return now.timeIntervalSince(at) < readRetention
    }

    /// Visible notes, newest first.
    public static func items(_ entries: [InboxEntry], unreadOnly: Bool = false, now: Date = Date()) -> [InboxEntry] {
        entries.filter { visible($0.note, now: now) && (!unreadOnly || $0.unread) }.sorted { a, b in
            a.note.createdAt != b.note.createdAt ? a.note.createdAt > b.note.createdAt : a.id < b.id
        }
    }

    public static func unreadCount(_ entries: [InboxEntry], now: Date = Date()) -> Int {
        entries.filter { $0.unread && visible($0.note, now: now) }.count
    }

    /// A note's body as a short plain preview.
    public static func preview(_ text: String) -> String {
        var s = text
        for (pattern, with) in [("```[\\s\\S]*?```", " "), ("!\\[[^\\]]*\\]\\([^)]*\\)", " "), ("\\[([^\\]]+)\\]\\([^)]*\\)", "$1"),
                                ("[`*_>#~]", ""), ("\\s+", " ")] {
            s = s.replacingOccurrences(of: pattern, with: with, options: .regularExpression)
        }
        s = s.trimmingCharacters(in: .whitespaces)
        return s.count > 200 ? String(s.prefix(199)).trimmingCharacters(in: .whitespaces) + "…" : s
    }

    /// What a reply sends: the note as a Markdown quote, then the reply, so the agent knows what it answers.
    public static func reply(note: String, reply: String) -> String {
        let said = reply.trimmingCharacters(in: .whitespacesAndNewlines)
        let quoted = note.replacingOccurrences(of: "\r\n", with: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !quoted.isEmpty else { return said }
        let block = quoted.split(separator: "\n", omittingEmptySubsequences: false)
            .map { $0.isEmpty ? ">" : "> \($0)" }.joined(separator: "\n")
        return said.isEmpty ? block : "\(block)\n\n\(said)"
    }
}

extension Session {
    /// An idle worker session with output the owner hasn't seen, or one marked unread.
    public var unreadWorker: Bool { agent == nil && archivedAt == nil && status == "idle" && unread == true }
}

/// What an Inbox feed needs from a connection.
public protocol InboxSource: AnyObject, Sendable {
    func watch() async throws -> InboxWatchResult
    func cancel(sub: String) async
    func events() async -> AsyncStream<InboxEventsParams>
    func closedSubscriptions() async -> AsyncStream<SubscriptionClosedParams>
}

public final class HostInboxSource: InboxSource {
    let conn: HostConnection

    public init(_ conn: HostConnection) { self.conn = conn }

    public func watch() async throws -> InboxWatchResult { try await conn.call(HostMethods.inboxWatch) }

    public func cancel(sub: String) async {
        _ = try? await conn.call(HostMethods.subscriptionCancel, SubscriptionCancelParams(sub: sub))
    }

    public func events() async -> AsyncStream<InboxEventsParams> { await conn.notifications(HostNotifications.inboxEvents) }

    public func closedSubscriptions() async -> AsyncStream<SubscriptionClosedParams> {
        await conn.notifications(HostNotifications.subscriptionClosed)
    }
}

/// Every durable note on one machine, kept live. A port of watchInbox in web/src/outpost/inbox.ts.
@MainActor
public final class InboxFeed {
    private let source: InboxSource
    private let onChange: @MainActor ([InboxNote]) -> Void
    private let retryAfter: Duration
    private var notes: [String: InboxNote] = [:]
    private var sub = ""
    private var live = true
    private var tasks: [Task<Void, Never>] = []

    public init(source: InboxSource, retryAfter: Duration = .seconds(5), onChange: @escaping @MainActor ([InboxNote]) -> Void) {
        self.source = source
        self.onChange = onChange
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

    private func watch() async {
        do {
            let result = try await source.watch()
            guard live else {
                await source.cancel(sub: result.sub)
                return
            }
            sub = result.sub
            notes = Dictionary(result.notes.map { ($0.id, $0) }, uniquingKeysWith: { $1 })
            onChange(Array(notes.values))
        } catch {
            guard live, !(error is ChannelClosed) else { return }
            sub = ""
            let retryAfter = retryAfter
            tasks.append(Task { [weak self] in
                try? await Task.sleep(for: retryAfter)
                guard !Task.isCancelled else { return }
                await self?.watch()
            })
        }
    }

    private func receive(_ batch: InboxEventsParams) {
        guard live, batch.sub == sub else { return }
        for event in batch.events {
            if event.type == .noteRemoved {
                notes[event.id] = nil
            } else if let note = event.note {
                notes[note.id] = note
            }
        }
        onChange(Array(notes.values))
    }
}
