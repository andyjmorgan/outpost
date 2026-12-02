import SwiftUI

/// Start-up: the server's config decides whether there is a sign-in; signed out shows the login screen.
struct AuthGate: View {
    let auth: Auth
    let app: AppModel
    @Environment(\.op) private var c

    var body: some View {
        Group {
            switch auth.state {
            case .checking:
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity).background(c.background)
            case .signedIn, .dev:
                RootShell(app: app)
            case .signedOut:
                LoginScreen(auth: auth)
            case .failed(let message):
                VStack(spacing: 12) {
                    Text(message).opFont(.footnote).foregroundStyle(c.mutedForeground).multilineTextAlignment(.center)
                    Button("Try again") { Task { await auth.start() } }.opStyle(.accentOutline, size: .small)
                }
                .padding(32)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(c.background)
            }
        }
        .task { await auth.start() }
        .onChange(of: auth.state) { _, state in
            if state == .signedIn { app.resume() }
        }
    }
}

/// One button: the provider's own page in the system browser sheet does the rest.
struct LoginScreen: View {
    let auth: Auth
    @Environment(\.op) private var c

    var body: some View {
        VStack(spacing: 0) {
            Spacer()
            Image("BrandMark").resizable().scaledToFit().frame(width: 64, height: 64)
            Text("Welcome back").opFont(.title2).foregroundStyle(c.foreground).padding(.top, 24)
            Text("Sign in to reach your machines").opFont(.footnote).foregroundStyle(c.mutedForeground).padding(.top, 6)
            Button {
                Task { await auth.signIn() }
            } label: {
                HStack(spacing: 6) {
                    if auth.signingIn { ProgressView().controlSize(.mini).tint(c.accent) }
                    Text("Sign in")
                }
                .frame(minWidth: 120)
            }
            .opStyle(.accentOutline, size: .regular)
            .disabled(auth.signingIn)
            .padding(.top, 28)
            if let error = auth.signInError {
                Text(error).opFont(.caption).foregroundStyle(c.danger).padding(.top, 10)
            }
            Spacer()
        }
        .padding(.horizontal, 32)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(c.background)
    }
}
