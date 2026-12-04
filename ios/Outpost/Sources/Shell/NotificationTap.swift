import UIKit
import UserNotifications
import Combine
import OutpostModel

@MainActor
final class NotificationTapDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate, ObservableObject {
    @Published var pending: NotificationTap?
    private var lastNotificationId: String?

    func application(_ application: UIApplication,
                     didFinishLaunchingWithOptions options: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        return true
    }

    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession,
                     options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        if let response = options.notificationResponse, response.actionIdentifier == UNNotificationDefaultActionIdentifier,
           let tap = NotificationTap(response.notification.request.content.userInfo) {
            receive(tap, id: response.notification.request.identifier)
        }
        return session.configuration
    }

    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter,
                                            didReceive response: UNNotificationResponse) async {
        guard response.actionIdentifier == UNNotificationDefaultActionIdentifier,
              let tap = NotificationTap(response.notification.request.content.userInfo) else { return }
        let id = response.notification.request.identifier
        await receive(tap, id: id)
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        PushNotifications.shared.didRegister(deviceToken)
    }

    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        PushNotifications.shared.didFail(error)
    }

    /// The open app shows "Needs you" in place, so no system banner on top of it.
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification)
        async -> UNNotificationPresentationOptions { [] }

    private func receive(_ tap: NotificationTap, id: String) {
        guard lastNotificationId != id else { return }
        lastNotificationId = id
        pending = tap
    }
}
