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
                            // The providers' rules set the button: Apple's logo must be black on white or
                            // white on black, Google's "G" must be on white inside a button edge, and
                            // GitHub's mark may only be black or white. So the buttons are white with
                            // Google's grey edge in every theme.
                            provider.glyph
                                .frame(width: 48, height: 48)
                                .background(Color.white)
                                .clipShape(RoundedRectangle(cornerRadius: OPRadius.md))
                                .contentShape(Rectangle())
                                .overlay(RoundedRectangle(cornerRadius: OPRadius.md).strokeBorder(Color(hex: 0x747775), lineWidth: 1))
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Sign in with \(provider.name)")
                    }
                }
                .padding(.top, 24)
                .disabled(auth.signingIn)
                .opacity(auth.signingIn ? 0.5 : 1)
                if auth.passwordSignIn {
                    // No provider hint, so the identity provider shows its own page with the password form.
                    Button("Use a password") { Task { await auth.signIn() } }
                        .opFont(.footnote)
                        .foregroundStyle(c.mutedForeground)
                        .padding(.top, 20)
                        .disabled(auth.signingIn)
                }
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

    /// The provider's own artwork, unaltered, from its brand kit (the web's LoginPage lists the kits),
    /// at the size that kit gives it in a 48 pt button.
    var glyph: some View {
        let asset = switch self {
        case .google: "ProviderGoogle"
        case .github: "ProviderGitHub"
        case .microsoft: "ProviderMicrosoft"
        case .apple: "ProviderApple"
        }
        let side: CGFloat = switch self {
        // The centre of Google's 44 pt icon-only button image, cut inside its edge and scaled with the button.
        case .google: 36
        case .github, .microsoft: 24
        // Apple's file is the whole button face: the padding around the logo is part of the artwork.
        case .apple: 48
        }
        return Image(asset).resizable().interpolation(.high).scaledToFit().frame(width: side, height: side)
    }
}
