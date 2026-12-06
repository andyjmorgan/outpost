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
        guard (try? await relay.features())?["github"] == true else { shown = false; return }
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
    @Environment(\.op) private var c

    var body: some View {
        if github.shown, let status = github.status {
            OPFormSection(title: "Integrations") {
                OPSettingsCard { row(status) }
            }
            .confirmationDialog("Disconnect GitHub?", isPresented: $confirming, titleVisibility: .visible) {
                Button("Disconnect", role: .destructive) { Task { await disconnect() } }
            }
        }
    }

    private func row(_ status: GitHubStatus) -> some View {
        HStack(spacing: 10) {
            OPIcon.github.view(size: 16).foregroundStyle(c.foreground)
            VStack(alignment: .leading, spacing: 2) {
                Text("GitHub").opFont(.callout).foregroundStyle(c.foreground)
                Text(hint(status)).opFont(.caption).foregroundStyle(c.faintForeground).lineLimit(1)
            }
            Spacer(minLength: 8)
            Button {
                if status.connected { confirming = true } else { openURL(server.appending(path: "preferences")) }
            } label: {
                (status.connected ? OPIcon.unplug : OPIcon.plug).view(size: 14)
            }
            .opStyle(status.connected ? .dangerOutline : .accentOutline, size: .iconSmall)
            .disabled(github.busy || !status.available)
            .accessibilityLabel(status.connected ? "Disconnect GitHub" : "Connect GitHub")
        }
        .padding(.horizontal, 16).padding(.vertical, 8)
        .frame(minHeight: 52)
    }

    private func hint(_ status: GitHubStatus) -> String {
        if !status.available { return "Not set up on this server" }
        if status.connected, let login = status.login { return "Connected as \(login)" }
        return "Connect on the web to build from repos"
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
    @Environment(\.openURL) private var openURL
    @Environment(\.op) private var c

    var body: some View {
        if push.status != .unknown, push.status != .offOnServer {
            OPFormSection(title: "Notifications") {
                OPSettingsCard {
                    HStack(spacing: 10) {
                        OPIcon.symbol("bell").view(size: 16).foregroundStyle(c.foreground)
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Needs you").opFont(.callout).foregroundStyle(c.foreground)
                            Text(hint).opFont(.caption).foregroundStyle(failed ? c.danger : c.faintForeground).lineLimit(2)
                        }
                        Spacer(minLength: 8)
                        switch push.status {
                        case .notAsked:
                            Button { Task { await push.askIfNeeded() } } label: { OPIcon.symbol("bell.badge").view(size: 14) }
                                .opStyle(.accentOutline, size: .iconSmall).accessibilityLabel("Turn on notifications")
                        case .denied:
                            Button { UIApplication.shared.open(URL(string: UIApplication.openSettingsURLString)!) } label: { OPIcon.symbol("gear").view(size: 14) }
                                .opStyle(.outline, size: .iconSmall).accessibilityLabel("Open Settings")
                        case .failed:
                            Button { Task { await push.start(relay: relay) } } label: { OPIcon.symbol("arrow.clockwise").view(size: 14) }
                                .opStyle(.outline, size: .iconSmall).accessibilityLabel("Try again")
                        default: EmptyView()
                        }
                    }
                    .padding(.horizontal, 16).padding(.vertical, 8)
                    .frame(minHeight: 52)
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
