import OutpostTransport
import UIKit

/// Tells the server whether this app is in front, so it knows when to leave the phone alone
/// and when to alert it (PresenceReporter). The app does not say which requests it showed, so
/// the server takes it that whoever has it in front sees everything there, as it did when it
/// went by the app's open connection.
@MainActor
final class AppPresence {
    static let shared = AppPresence()

    /// One for as long as the account stays signed in.
    private var reporter: PresenceReporter?
    /// Changes are passed on one after another, in the order they happened.
    private var passing: Task<Void, Never>?

    /// Call with every change of the scene's phase. In front is `.active` and nothing else: the
    /// app switcher and a notification pulled over the app are not.
    func set(active: Bool, relay: RelayAPI) {
        if reporter == nil {
            // One name for this install, the one its push registration goes by.
            let client = PushNotifications.installation
            reporter = PresenceReporter(
                supported: { (try? await relay.features()).map { $0["presence"] == true } },
                send: { try await relay.putPresence(client: client, active: $0) })
        }
        pass(active)
    }

    /// Before sign-out, while the account's token still works: gives the lease up.
    func signOut() async {
        pass(false)
        await passing?.value
        reporter = nil
    }

    private func pass(_ active: Bool) {
        guard let reporter else { return }
        // The system may suspend the app moments after it leaves the front. Ask for the time to
        // say so: otherwise the lease stands until it runs out, and the phone stays quiet.
        let background = active ? UIBackgroundTaskIdentifier.invalid
            : UIApplication.shared.beginBackgroundTask(withName: "presence", expirationHandler: nil)
        let before = passing
        passing = Task {
            await before?.value
            await reporter.set(active: active)
            guard !active else { return }
            await reporter.settled()
            if background != .invalid { UIApplication.shared.endBackgroundTask(background) }
        }
    }
}
