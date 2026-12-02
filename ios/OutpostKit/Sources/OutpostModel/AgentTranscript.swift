import Foundation
import OutpostWire

public enum AgentTranscript {
    public static let turnId = "transcript"

    public static func items(_ messages: [ClaudeHistoryMessage], sessionId: String) -> [SessionItem] {
        var items: [SessionItem] = []
        var tools: [String: Int] = [:]
        for message in messages {
            let blocks: [JSONValue] = if case .array(let a) = message.content { a } else { [["type": "text", "text": message.content]] }
            let at = message.at ?? ""
            for (index, block) in blocks.enumerated() {
                guard case .object = block, let type = block["type"]?.stringValue else { continue }
                func add(_ id: String, _ kind: String, _ status: ItemStatus, _ body: JSONValue) {
                    items.append(SessionItem(id: id, sessionId: sessionId, turnId: turnId, ordinal: items.count, type: kind,
                                             status: status, startedAt: at, body: body))
                }
                switch type {
                case "tool_use":
                    let id = block["id"]?.stringValue ?? "\(message.uuid):\(index)"
                    tools[id] = items.count
                    add("tool:" + id, "tool", .running,
                        ["name": block["name"] ?? "", "input": block["input"] ?? .object([:]), "output": ""])
                case "tool_result":
                    guard let id = block["tool_use_id"]?.stringValue, let i = tools[id],
                          case .object(var body) = items[i].body else { continue }
                    body["output"] = .string(text(block["content"]))
                    items[i].body = .object(body)
                    items[i].status = block["is_error"] == .bool(true) ? .failed : .completed
                    items[i].endedAt = message.at
                case "text", "thinking":
                    let text = block[type == "thinking" ? "thinking" : "text"]?.stringValue ?? ""
                    let kind = type == "thinking" ? "reasoning" : message.role == "user" ? "user_message" : "assistant_message"
                    add("\(message.uuid):\(index)", kind, .completed, ["text": .string(text)])
                default:
                    continue
                }
            }
        }
        return items
    }

    public static func merge(_ messages: [ClaudeHistoryMessage], hasOlder: Bool,
                             page: ClaudeHistoryResult) -> (messages: [ClaudeHistoryMessage], hasOlder: Bool) {
        var byId = Dictionary(messages.map { ($0.uuid, $0) }, uniquingKeysWith: { $1 })
        for message in page.messages { byId[message.uuid] = message }
        let merged = byId.values.sorted { $0.position < $1.position }
        let older = merged.first?.uuid == page.messages.first?.uuid ? page.truncated : hasOlder
        return (merged, older)
    }

    private static func text(_ content: JSONValue?) -> String {
        guard let content else { return "" }
        if let s = content.stringValue { return s }
        if case .array(let parts) = content, parts.allSatisfy({ $0["type"]?.stringValue == "text" }) {
            return parts.compactMap { $0["text"]?.stringValue }.joined(separator: "\n")
        }
        guard let data = try? JSONEncoder().encode(content) else { return "" }
        return String(decoding: data, as: UTF8.self)
    }
}
