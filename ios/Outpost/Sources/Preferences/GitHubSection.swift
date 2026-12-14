import Observation
import OutpostTransport
import SwiftUI

/// The account's GitHub connection, behind the github flag. The screen loads it: the section draws nothing until it is known.
@MainActor @Observable
final class GitHubIntegration {
    private(set) var shown = false
    private(set) var status: GitHubStatus?
    private(set) var busy = false
    @ObservationIgnored private let relay: () -> RelayAPI

    init(relay: @escaping () -> RelayAPI) {
        self.relay = relay
    }

    func load() async {
        let relay = relay()
        guard await relay.feature("github") else { shown = false; return }
        guard let fresh = try? await relay.githubStatus() else { return }
        status = fresh
        shown = true
    }

    /// False when GitHub did not confirm revoking the grant.
    func disconnect() async throws -> Bool {
        busy = true
        defer { busy = false }
        let revoked = try await relay().disconnectGitHub()
        status = GitHubStatus(available: true, connected: false)
        return revoked
    }
}

/// Integrations. Connecting happens on the web: the server ties GitHub's sign-in to the browser that starts it,
/// so the phone opens Preferences there and reads the result when it comes back.
struct GitHubSection: View {
    let github: GitHubIntegration
    let server: URL
    let toasts: ToastCenter
    @State private var confirming = false
    @Environment(\.openURL) private var openURL

    var body: some View {
        if github.shown, let status = github.status {
            Section {
                LabeledContent {
                    Text(value(status))
                } label: {
                    Label { Text("GitHub") } icon: { OPIcon.github.view(size: 17) }
                }
                if status.available {
                    if status.connected {
                        Button("Disconnect GitHub", role: .destructive) { confirming = true }
                            .disabled(github.busy)
                    } else {
                        Button("Connect GitHub") { openURL(server.appending(path: "preferences")) }
                            .disabled(github.busy)
                    }
                }
            } header: {
                Text("Integrations")
                    .confirmationDialog("Disconnect GitHub?", isPresented: $confirming, titleVisibility: .visible) {
                        Button("Disconnect", role: .destructive) { Task { await disconnect() } }
                    }
            } footer: {
                if status.available, !status.connected { Text("Connect on the web to build from repos.") }
            }
        }
    }

    private func value(_ status: GitHubStatus) -> String {
        if !status.available { return "Not set up on this server" }
        if status.connected { return status.login ?? "Connected" }
        return "Not connected"
    }

    private func disconnect() async {
        do {
            if try await !github.disconnect() {
                toasts.show(OPToast(id: "github", kind: .error, title: "GitHub did not confirm",
                                    description: "Remove Outpost under Settings → Applications on GitHub.", duration: .seconds(12)))
            }
        } catch {
            toasts.show(OPToast(id: "github", kind: .error, title: "GitHub could not be disconnected"))
        }
    }
}

/// Whether this device gets pushes, and the one step that would change it.
struct NotificationsSection: View {
    let relay: RelayAPI
    let push = PushNotifications.shared
    @Environment(\.op) private var c

    var body: some View {
        if push.status != .unknown, push.status != .offOnServer {
            Section("Notifications") {
                LabeledContent {
                    EmptyView()
                } label: {
                    Text("Needs you")
                    Text(hint).foregroundStyle(failed ? c.danger : Color.secondary)
                }
                switch push.status {
                case .notAsked:
                    Button("Turn on notifications") { Task { await push.askIfNeeded() } }
                case .denied:
                    Button("Open Settings") { UIApplication.shared.open(URL(string: UIApplication.openSettingsURLString)!) }
                case .failed:
                    Button("Try again") { Task { await push.start(relay: relay) } }
                default: EmptyView()
                }
            }
        }
    }

    private var failed: Bool { if case .failed = push.status { true } else { false } }

    private var hint: String {
        switch push.status {
        case .notAsked: "Alerts when a session needs you."
        case .denied: "Turned off for Outpost in Settings."
        case .waitingForToken: "Registering this device…"
        case .registered: "On for this device."
        case .failed(let reason): reason
        case .unknown, .offOnServer: ""
        }
    }
}
