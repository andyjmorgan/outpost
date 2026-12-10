import Foundation

/// A session_send delivered as one block, so the transcript can tell the caller from the person.
public struct AgentMessage: Equatable, Sendable {
    public var from: String?
    public var session: String?
    public var machine: String?
    public var source: String?
    public var reply: Bool
    public var body: String

    public var mcp: Bool { source == "mcp" }

    /// The name to show. MCP with no name is "MCP".
    public var title: String {
        if let from, !from.isEmpty { return from }
        return mcp ? "MCP" : "Agent"
    }

    /// The block, or nil when the text is an ordinary message.
    public static func parse(_ text: String) -> AgentMessage? {
        let raw = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard raw.hasPrefix("<agent-message"), raw.hasSuffix("</agent-message>"),
              let gt = raw.firstIndex(of: ">") else { return nil }
        if raw.index(before: gt) < raw.endIndex, raw[raw.index(before: gt)] == "/" { return nil }
        let open = raw[raw.index(raw.startIndex, offsetBy: "<agent-message".count)..<gt]
        guard let attrs = attributes(String(open)) else { return nil }
        var rest = String(raw[raw.index(after: gt)...])
        guard rest.hasPrefix("\n"), rest.hasSuffix("\n</agent-message>") else { return nil }
        rest.removeFirst()
        rest.removeLast("</agent-message>".count + 1)
        return AgentMessage(
            from: attrs["from"], session: attrs["session"], machine: attrs["machine"], source: attrs["source"],
            reply: attrs["reply"] == "yes",
            body: rest.replacingOccurrences(of: "\\</agent-message>", with: "</agent-message>")
        )
    }
}

private func attributes(_ source: String) -> [String: String]? {
    var out: [String: String] = [:]
    var i = source.startIndex
    while i < source.endIndex {
        while i < source.endIndex, source[i] == " " { i = source.index(after: i) }
        if i >= source.endIndex { break }
        guard let eq = source[i...].firstIndex(of: "="), source.index(after: eq) < source.endIndex,
              source[source.index(after: eq)] == "\"" else { return nil }
        let name = String(source[i..<eq])
        guard name.allSatisfy({ $0.isLetter && $0.isLowercase }) else { return nil }
        let valueStart = source.index(eq, offsetBy: 2)
        guard let end = source[valueStart...].firstIndex(of: "\"") else { return nil }
        out[name] = decode(String(source[valueStart..<end]))
        i = source.index(after: end)
    }
    return out
}

private func decode(_ s: String) -> String {
    s.replacingOccurrences(of: "&lt;", with: "<")
        .replacingOccurrences(of: "&quot;", with: "\"")
        .replacingOccurrences(of: "&amp;", with: "&")
}
