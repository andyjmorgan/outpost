import OutpostTransport
import SwiftUI
import UIKit
import UserNotifications

/// Remote notifications: one installation per install, registered only while the server offers `apns`.
@MainActor @Observable
final class PushNotifications {
    static let shared = PushNotifications()

    enum Status: Equatable {
        case unknown, offOnServer, notAsked, denied, waitingForToken, registered, failed(String)
    }

    private(set) var status: Status = .unknown

    @ObservationIgnored private var relay: RelayAPI?
    @ObservationIgnored private var enabled = false
    @ObservationIgnored private var token: String?
    @ObservationIgnored private var registered: String?

    #if DEBUG
    static let environment = "sandbox"
    #else
    static let environment = "production"
    #endif

    static var installation: UUID {
        let key = "outpost.push.installation"
        if let saved = UserDefaults.standard.string(forKey: key), let id = UUID(uuidString: saved) { return id }
        let id = UUID()
        UserDefaults.standard.set(id.uuidString, forKey: key)
        return id
    }

    /// Signed in, and each time the app comes forward: asks once, then registers while allowed.
    func start(relay: RelayAPI) async {
        self.relay = relay
        guard let features = try? await relay.features() else { return }
        enabled = features["apns"] == true
        guard enabled else { status = .offOnServer; return }
        await askIfNeeded()
    }

    func askIfNeeded() async {
        guard enabled else { return }
        let center = UNUserNotificationCenter.current()
        switch await center.notificationSettings().authorizationStatus {
        case .notDetermined:
            status = .notAsked
            guard (try? await center.requestAuthorization(options: [.alert, .badge, .sound])) == true else {
                status = .denied
                return
            }
        case .denied:
            status = .denied
            return
        default: break
        }
        if registered == nil { status = .waitingForToken }
        UIApplication.shared.registerForRemoteNotifications()
    }

    func didFail(_ error: Error) {
        status = .failed(error.localizedDescription)
    }

    func didRegister(_ deviceToken: Data) {
        token = deviceToken.map { String(format: "%02x", $0) }.joined()
        Task { await sendToken() }
    }

    private func sendToken() async {
        guard enabled, let relay, let token, token != registered else { return }
        do {
            try await relay.registerPush(installation: Self.installation, token: token, environment: Self.environment)
            registered = token
            status = .registered
        } catch {
            status = .failed(MCPAccess.refusal(error))
        }
    }

    /// Before sign-out, while the account's token still works.
    func signOut() async {
        defer { registered = nil; relay = nil; enabled = false; status = .unknown }
        guard let relay, registered != nil else { return }
        try? await relay.unregisterPush(installation: Self.installation)
    }

    func clear(sessionId: String) {
        let center = UNUserNotificationCenter.current()
        center.getDeliveredNotifications { delivered in
            let ids = delivered.filter { ($0.request.content.userInfo["sessionId"] as? String) == sessionId
                || $0.request.content.threadIdentifier == sessionId }.map(\.request.identifier)
            center.removeDeliveredNotifications(withIdentifiers: ids)
        }
    }

    func setBadge(_ count: Int) {
        UNUserNotificationCenter.current().setBadgeCount(count)
    }
}
