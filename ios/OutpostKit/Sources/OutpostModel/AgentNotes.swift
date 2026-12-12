import Foundation
import Observation
import OutpostWire

/// Notes a session's agent sent the person (notify_operator), kept on this device until opened or cleared.
/// A port of web/src/session/notes.ts.
@MainActor @Observable
public final class AgentNotes {
    public struct Note: Codable, Equatable, Identifiable, Sendable {
        public var id: String
        public var title: String
        public var body: String
        public var steer: Bool
        public var hostId: String
        public var sessionId: String?
        public var requestId: String?
        public var agent: Bool
        public var machine: String
        public var at: String

        public init(id: String, title: String, body: String, steer: Bool, hostId: String, sessionId: String? = nil,
                    requestId: String? = nil, agent: Bool = false, machine: String, at: String) {
            self.id = id
            self.title = title
            self.body = body
            self.steer = steer
            self.hostId = hostId
            self.sessionId = sessionId
            self.requestId = requestId
            self.agent = agent
            self.machine = machine
            self.at = at
        }
    }

    public private(set) var notes: [Note]
    private let defaults: UserDefaults
    private static let key = "outpost.agentNotes"
    private static let max = 40

    public init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        notes = defaults.data(forKey: Self.key).flatMap { try? JSONDecoder().decode([Note].self, from: $0) } ?? []
    }

    /// The words a notice shows, as describeNotice words them on the web.
    public static func note(_ n: OperatorNoticeParams, hostId: String, machine: String, row: ActivityRow?) -> Note {
        let steer = n.kind != .info
        let words = n.reason.map { _ in "Reminder" } ?? n.message.flatMap { $0.isEmpty ? nil : $0 }
        return Note(id: n.id, title: row?.title ?? "Your agent", body: words ?? (steer ? "Needs your attention" : "Sent you a note"),
                    steer: steer, hostId: hostId, sessionId: n.sessionId, requestId: n.requestId,
                    agent: row?.session.agent != nil, machine: machine, at: n.at)
    }

    public func remember(_ note: Note) {
        save(Array(([note] + notes.filter { $0.id != note.id }).prefix(Self.max)))
    }

    public func dismiss(_ id: String) { save(notes.filter { $0.id != id }) }

    public func clear() { save([]) }

    private func save(_ next: [Note]) {
        notes = next
        defaults.set(try? JSONEncoder().encode(next), forKey: Self.key)
    }
}
