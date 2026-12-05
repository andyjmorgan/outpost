import SwiftUI

/// Start-up: the server's config decides whether there is a sign-in; signed out shows the login screen.
struct AuthGate: View {
    let auth: Auth
    let app: AppModel
    @Environment(\.op) private var c

    private struct FavoriteImport: Equatable {
        let account: String?
        let hosts: [String]
    }

    private var favoriteImport: FavoriteImport {
        let account: String? = switch auth.state {
        case .signedIn: auth.subject
        case .dev: "dev"
        default: nil
        }
        return FavoriteImport(account: account, hosts: app.activity.hosts.filter(\.favoriteAgents).map(\.hostId))
    }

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
        .task(id: favoriteImport) {
            let source = favoriteImport
            await app.favorites.migrate(account: source.account, hosts: source.hosts, manager: app.transport.manager)
        }
        .onChange(of: auth.state) { _, state in
            if state == .signedIn {
                app.resume()
                Task { await PushNotifications.shared.start(relay: app.transport.relay) }
            }
        }
    }
}

/// The web's sign-in: one button per identity provider, each going straight to that provider.
struct LoginScreen: View {
    let auth: Auth
    @Environment(\.op) private var c

    var body: some View {
        VStack(spacing: 0) {
            Spacer()
            VStack(spacing: 0) {
                Image("BrandMark").resizable().scaledToFit().frame(width: 64, height: 64)
                Text("Welcome back").opFont(.title2).foregroundStyle(c.foreground).padding(.top, 24)
                Text("Sign in to reach your machines").opFont(.footnote).foregroundStyle(c.mutedForeground).padding(.top, 6)
                HStack(spacing: 16) {
                    ForEach(Auth.Provider.offered) { provider in
                        Button { Task { await auth.signIn(with: provider) } } label: {
                            provider.glyph.foregroundStyle(c.foreground)
                                .frame(width: 48, height: 48)
                                .clipShape(RoundedRectangle(cornerRadius: OPRadius.md))
                                .contentShape(Rectangle())
                                .overlay(RoundedRectangle(cornerRadius: OPRadius.md).strokeBorder(c.border, lineWidth: 1))
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Sign in with \(provider.name)")
                    }
                }
                .padding(.top, 24)
                .disabled(auth.signingIn)
                .opacity(auth.signingIn ? 0.5 : 1)
                if let error = auth.signInError {
                    Text(error).opFont(.caption).foregroundStyle(c.danger).multilineTextAlignment(.center).padding(.top, 12)
                }
            }
            Spacer()
            Text("Built with questionable decisions and caffeine").opFont(.footnote).foregroundStyle(c.mutedForeground)
                .multilineTextAlignment(.center)
                .padding(.bottom, 16)
        }
        .padding(.horizontal, 16)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(c.background)
    }
}

extension Auth.Provider {
    var name: String {
        switch self {
        case .google: "Google"
        case .github: "GitHub"
        case .microsoft: "Microsoft"
        case .apple: "Apple"
        }
    }

    var glyph: some View {
        let asset = switch self {
        case .google: "ProviderGoogle"
        case .github: "ProviderGitHub"
        case .microsoft: "ProviderMicrosoft"
        case .apple: "ProviderApple"
        }
        // Apple's rules for its button: its own artwork, black on white in every theme, filling the
        // button because the padding around the logo is part of the file. The others are bare marks.
        let side: CGFloat = self == .apple ? 48 : 24
        return Image(asset).resizable().scaledToFit().frame(width: side, height: side)
    }
}
