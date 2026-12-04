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

extension SessionState {
    /// With a link, a different pending request must never stand in for the one that was tapped.
    public func pinnedRequest(linkedTo id: String?) -> SessionRequest? {
        guard let id else { return pendingRequests.first }
        guard let request = requests[id], request.status == .pending else { return nil }
        return request
    }
}
