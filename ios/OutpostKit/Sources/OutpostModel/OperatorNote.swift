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

    /// True for this tool, whether the name is plain or mcp__server__notify_operator.
    private static func isNotify(_ name: String?) -> Bool {
        guard let name, !name.isEmpty else { return false }
        if name == "notify_operator" { return true }
        let parts = name.components(separatedBy: "__")
        return parts.count >= 3 && parts[0] == "mcp" && parts.dropFirst(2).joined(separator: "__") == "notify_operator"
    }
}
