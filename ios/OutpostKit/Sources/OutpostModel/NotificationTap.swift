import Foundation
import OutpostWire

/// Push metadata only selects a screen. The host supplies the prompt and its actions.
public struct NotificationTap: Equatable, Sendable {
    public let hostId: String
    public let sessionId: String
    public let requestId: String?
    public let fromAgent: Bool

    public init?(_ info: [AnyHashable: Any]) {
        guard let host = info["hostId"] as? String, !host.isEmpty, host.utf8.count <= 128,
              let session = info["sessionId"] as? String, !session.isEmpty, session.utf8.count <= 128 else { return nil }
        hostId = host
        sessionId = session
        let attention = info["attention"] as? String
        fromAgent = attention == nil
        requestId = fromAgent || attention == "approval" || attention == "question" ? info["requestId"] as? String : nil
    }
}

extension NotificationTap {
    /// Whether a notification that arrives while the app is in front is shown over it.
    ///
    /// The app shows what a session asks in place ("Needs you"), so a banner on top of that
    /// says nothing new. A note an agent sent the person itself (`notify_operator`) is shown
    /// nowhere in the app, so its banner is the only place it can be read. Such a note has no
    /// `attention`; one that only points at a pending request has a `requestId`.
    public static func showsOverApp(_ info: [AnyHashable: Any]) -> Bool {
        info["attention"] == nil && info["requestId"] == nil
    }
}

extension SessionState {
    public enum RequestTarget: Equatable, Sendable {
        case ended, missing, parent
        case child(String)
    }

    /// Resolve the nearest owning agent. A missing item is older history, not the parent.
    public func requestTarget(_ id: String) -> RequestTarget {
        guard let request = requests[id], request.status == .pending else { return .ended }
        let byId = Dictionary(items.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        guard var item = byId[request.itemId] else { return .missing }
        var visited = Set<String>()
        while let parent = item.parentItemId {
            guard visited.insert(item.id).inserted, let ancestor = byId[parent] else { return .missing }
            if ancestor.type == "subagent" { return .child(ancestor.id) }
            item = ancestor
        }
        return .parent
    }

    /// With a link, a different pending request must never stand in for the one that was tapped.
    public func pinnedRequest(linkedTo id: String?) -> SessionRequest? {
        guard let id else { return pendingRequests.first }
        guard let request = requests[id], request.status == .pending else { return nil }
        return request
    }
}
