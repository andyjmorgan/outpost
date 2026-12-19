import Foundation
import OutpostTransport

/// A notify_operator tool call, read as the note it sent. The stored item stays a tool call.
/// This only decides how the canvas draws it: the message, outside the folded run of steps.
public struct OperatorNote: Equatable, Sendable {
    /// steer is the tool's own default when kind is left out.
    public var kind: String
    public var message: String
    /// Why it did not send, when the call failed. Empty when it did.
    public var reason: String
    public var failed: Bool
    public var running: Bool
    public var label: String

    /// The note a tool item sent, or nil when the item is some other tool.
    public static func read(_ item: SessionItem) -> OperatorNote? {
        guard item.type == "tool", isNotify(item.body["name"]?.stringValue) else { return nil }
        let input = item.body["input"]
        // Left out, kind is steer: a call that says nothing is never quietly made less urgent.
        let kind = input?["kind"]?.stringValue == "info" ? "info" : "steer"
        let message = input?["message"]?.stringValue ?? ""
        let failed = ["failed", "blocked", "interrupted", "declined"].contains(item.status.rawValue) || item.body["isError"] == .bool(true)
        let running = !failed && ["running", "waiting"].contains(item.status.rawValue)
        let label = failed ? "Not sent" : running ? "Notifying you" : kind == "steer" ? "Needs you" : "Notified you"
        let output = item.body["output"]?.stringValue?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return OperatorNote(kind: kind, message: message, reason: failed ? output : "", failed: failed, running: running, label: label)
    }

    private static func isNotify(_ name: String?) -> Bool { names(name, "notify_operator") }

    /// True when a tool call's name is `tool`, plain or as mcp__server__<tool>.
    static func names(_ name: String?, _ tool: String) -> Bool {
        guard let name, !name.isEmpty else { return false }
        if name == tool { return true }
        let parts = name.components(separatedBy: "__")
        return parts.count >= 3 && parts[0] == "mcp" && parts.dropFirst(2).joined(separator: "__") == tool
    }
}

/// A question_ask call as the question it filed. A port of askedQuestion in web/src/session/questionRows.ts.
public struct AskedQuestion: Equatable, Sendable {
    public var title: String
    /// "3 options · recommended Switch tonight · asks again on 20 Dec", or "2 questions".
    public var detail: String
    public var reason: String
    public var failed: Bool
    public var running: Bool
    public var label: String

    public static func read(_ item: SessionItem) -> AskedQuestion? {
        guard item.type == "tool", OperatorNote.names(item.body["name"]?.stringValue, "question_ask") else { return nil }
        let input = item.body["input"]
        let options = (input?["options"]).list
        let parts = (input?["questions"]).list
        let recommended = options.first { $0["id"] != nil && $0["id"] == input?["recommended"] }?["label"]?.stringValue
        // The date, not "tomorrow": the row stays in the chat long after it was true.
        let again = (input?["askAgainAfter"]?.stringValue).flatMap(Timestamp.parse)
        let detail = [
            !parts.isEmpty ? "\(parts.count) questions" : !options.isEmpty ? "\(options.count) options" : "",
            parts.isEmpty ? recommended.map { "recommended \($0)" } ?? "" : "",
            again.map { "asks again on \($0.formatted(.dateTime.day().month(.abbreviated)))" } ?? "",
        ].filter { !$0.isEmpty }.joined(separator: " · ")
        let failed = ["failed", "blocked", "interrupted", "declined"].contains(item.status.rawValue) || item.body["isError"] == .bool(true)
        let running = !failed && ["running", "waiting"].contains(item.status.rawValue)
        let output = item.body["output"]?.stringValue?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return AskedQuestion(title: input?["title"]?.stringValue ?? "", detail: detail, reason: failed ? output : "",
                             failed: failed, running: running, label: failed ? "Not asked" : running ? "Asking you" : "Asked you")
    }
}

/// A closed question as its asker was told, from the user message Outpost wrote: who closed it, the choice and the
/// person's words. A port of questionOutcome in web/src/session/questionRows.ts.
public struct QuestionOutcome: Equatable, Sendable {
    public struct Part: Equatable, Sendable {
        public var header: String
        public var answer: String
        public var chosen: Bool
    }

    public var title: String
    public var dropped: Bool
    /// The other agent that answered for the person; empty when the person did.
    public var via: String
    public var option: String
    public var parts: [Part]
    public var note: String
    /// The words inside the block the agent was sent.
    public var received: String

    /// "Answer", "Dropped", or either "for you" when another agent did it.
    public var verb: String { dropped ? (via.isEmpty ? "Dropped" : "Dropped, for you") : via.isEmpty ? "Answer" : "Answer, for you" }

    public static func read(_ body: JSONValue) -> QuestionOutcome? {
        let origin = body["origin"]
        guard origin?["kind"]?.stringValue == "question" else { return nil }
        let text = (body["text"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let received = text.firstMatch(of: /^<outpost-answer\b[^>]*>\n?([\s\S]*?)\n?<\/outpost-answer>\s*$/).map { String($0.1) } ?? text
        return QuestionOutcome(
            title: origin?["title"]?.stringValue ?? "",
            dropped: origin?["outcome"]?.stringValue == "dropped",
            via: origin?["by"]?.stringValue == "delegate" ? (origin?["via"]?.stringValue).flatMap { $0.isEmpty ? nil : $0 } ?? "Another agent" : "",
            option: origin?["option"]?["label"]?.stringValue ?? "",
            parts: (origin?["answers"]).list.map { a in
                let label = a["option"]?["label"]?.stringValue ?? ""
                return Part(header: [a["header"]?.stringValue, a["question"]?.stringValue].compactMap { $0 }.first { !$0.isEmpty } ?? "",
                            answer: label.isEmpty ? a["text"]?.stringValue ?? "" : label, chosen: !label.isEmpty)
            },
            note: origin?["text"]?.stringValue ?? "",
            received: received.trimmingCharacters(in: .whitespacesAndNewlines))
    }
}

private extension Optional where Wrapped == JSONValue {
    var list: [JSONValue] { if case .array(let a)? = self { a } else { [] } }
}
