import OutpostTransport
import SwiftUI

/// Integrations, behind the github flag. Connecting happens on the web: the server ties GitHub's sign-in to the
/// browser that starts it, so the phone opens Preferences there and reads the result when it comes back.
struct GitHubSection: View {
    let relay: RelayAPI
    let server: URL
    let toasts: ToastCenter
    @State private var shown = false
    @State private var status: GitHubStatus?
    @State private var busy = false
    @State private var confirming = false
    @Environment(\.openURL) private var openURL
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.op) private var c

    var body: some View {
        Group {
            if shown, let status {
                OPFormSection(title: "Integrations") {
                    OPSettingsCard { row(status) }
                }
            }
        }
        .task { await load() }
        .onChange(of: scenePhase) { _, phase in if phase == .active { Task { await load() } } }
        .confirmationDialog("Disconnect GitHub?", isPresented: $confirming, titleVisibility: .visible) {
            Button("Disconnect", role: .destructive) { Task { await disconnect() } }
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
            .disabled(busy || !status.available)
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

    private func load() async {
        guard (try? await relay.features())?["github"] == true else { shown = false; return }
        guard let fresh = try? await relay.githubStatus() else { return }
        status = fresh
        shown = true
    }

    private func disconnect() async {
        busy = true
        defer { busy = false }
        do {
            let revoked = try await relay.disconnectGitHub()
            status = GitHubStatus(available: true, connected: false, login: nil, connectedAt: nil)
            if !revoked {
                toasts.show(OPToast(id: "github", kind: .error, title: "GitHub did not confirm",
                                    description: "Remove Outpost under Settings → Applications on GitHub.", duration: .seconds(12)))
            }
        } catch {
            toasts.show(OPToast(id: "github", kind: .error, title: "GitHub could not be disconnected"))
        }
    }
}
