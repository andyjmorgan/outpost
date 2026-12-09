import Testing
@testable import OutpostModel
import OutpostWire

@Test func operatorAndPermissionNotificationTargets() throws {
    let operatorTap = try #require(NotificationTap(["hostId": "h", "sessionId": "s"]))
    #expect(operatorTap.fromAgent && operatorTap.hostId == "h" && operatorTap.sessionId == "s")
    #expect(operatorTap.requestId == nil)
    #expect(NotificationTap(["hostId": "h", "sessionId": "s", "requestId": "r2"])?.requestId == "r2")
    #expect(NotificationTap(["sessionId": "s"]) == nil)

    let tap = try #require(NotificationTap(["hostId": "h", "sessionId": "s", "attention": "approval", "requestId": "r2"]))
    var state = SessionState()
    func request(_ id: String) -> SessionRequest {
        SessionRequest(id: id, sessionId: "s", turnId: "t", itemId: "i", kind: .command, status: .pending,
                       title: "Test", detail: .null, options: [], questions: [], answer: .live, createdAt: id)
    }
    state.requests = ["r1": request("r1"), "r2": request("r2")]
    #expect(state.pinnedRequest(linkedTo: tap.requestId)?.id == "r2")
    state.requests["r2"]?.status = .resolved
    #expect(state.pinnedRequest(linkedTo: tap.requestId) == nil)
    #expect(state.pinnedRequest(linkedTo: nil)?.id == "r1")
}

@Test func onlyANoteFromAnAgentShowsOverTheOpenApp() {
    // What a session asks is shown in place.
    #expect(!NotificationTap.showsOverApp(["hostId": "h", "sessionId": "s", "attention": "approval", "requestId": "r1"]))
    #expect(!NotificationTap.showsOverApp(["hostId": "h", "sessionId": "s", "attention": "completed"]))
    // So is the request a generic ping points at.
    #expect(!NotificationTap.showsOverApp(["hostId": "h", "sessionId": "s", "requestId": "r1"]))
    // A note in the agent's own words is shown nowhere else.
    #expect(NotificationTap.showsOverApp(["hostId": "h", "sessionId": "s"]))
    #expect(NotificationTap.showsOverApp([:]))
    // So is a reminder, which carries a reason and no words; tapping it opens the session.
    let reminder: [AnyHashable: Any] = ["hostId": "h", "sessionId": "s", "reason": "reminder"]
    #expect(NotificationTap.showsOverApp(reminder))
    #expect(NotificationTap(reminder) == NotificationTap(["hostId": "h", "sessionId": "s"]))
}
