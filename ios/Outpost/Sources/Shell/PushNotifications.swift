import OutpostTransport
import SwiftUI
import UIKit
import UserNotifications

/// Remote notifications: one installation per install, registered only while the server offers `apns`.
/// The payload is generic by design; a tap opens the session and its state is read over the encrypted channel.
@MainActor @Observable
final class PushNotifications: NSObject {
    static let shared = PushNotifications()

    struct Target: Equatable {
        let sessionId: String?
        let hostId: String?
    }

    /// Set when a notification is tapped; the shell routes it and clears it.
    var tapped: Target?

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

    func attach() {
        UNUserNotificationCenter.current().delegate = self
    }

    /// Signed in: registers if the server sends pushes and the user already allowed notifications.
    func start(relay: RelayAPI) async {
        self.relay = relay
        enabled = (try? await relay.features())?["apns"] == true
        guard enabled else { return }
        let settings = await UNUserNotificationCenter.current().notificationSettings()
        if [.authorized, .provisional, .ephemeral].contains(settings.authorizationStatus) {
            UIApplication.shared.registerForRemoteNotifications()
        }
    }

    /// The first moment a notification would help: a session started, or one waiting on you.
    func askIfNeeded() {
        guard enabled else { return }
        Task {
            let center = UNUserNotificationCenter.current()
            guard await center.notificationSettings().authorizationStatus == .notDetermined,
                  (try? await center.requestAuthorization(options: [.alert, .badge, .sound])) == true else { return }
            UIApplication.shared.registerForRemoteNotifications()
        }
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
        } catch {}
    }

    /// Before sign-out, while the account's token still works.
    func signOut() async {
        defer { registered = nil; relay = nil; enabled = false }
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

extension PushNotifications: UNUserNotificationCenterDelegate {
    /// The open app shows "Needs you" in place, so no system banner on top of it.
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification)
        async -> UNNotificationPresentationOptions { [] }

    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse) async {
        let info = response.notification.request.content.userInfo
        let target = Target(sessionId: info["sessionId"] as? String, hostId: info["hostId"] as? String)
        await MainActor.run { PushNotifications.shared.tapped = target }
    }
}

final class OutpostAppDelegate: NSObject, UIApplicationDelegate {
    func application(_ application: UIApplication,
                     didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        MainActor.assumeIsolated { PushNotifications.shared.attach() }
        return true
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        MainActor.assumeIsolated { PushNotifications.shared.didRegister(deviceToken) }
    }
}
