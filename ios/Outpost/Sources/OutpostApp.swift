import OutpostTransport
import SwiftUI

@main
struct OutpostApp: App {
    @UIApplicationDelegateAdaptor(OutpostAppDelegate.self) private var delegate
    @State private var startup = Startup.load()

    @AppStorage("outpost.palette") private var palette = OutpostPalette.outpost
    @AppStorage("outpost.appearance") private var appearance = "system"

    var body: some Scene {
        WindowGroup {
            ThemedRoot(palette: palette) {
                switch startup {
                case .ready(let auth, let app):
                    AuthGate(auth: auth, app: app)
                        .environment(auth)
                case .failed(let message):
                    ContentUnavailableView("Outpost", systemImage: "exclamationmark.triangle", description: Text(message))
                }
            }
            .onAppear { applyAppearance() }
            .onChange(of: appearance) { applyAppearance() }
        }
        .commands { OutpostCommands() }
    }

    /// Set on the window: SwiftUI's preferredColorScheme(nil) doesn't return to the system once Dark or Light was set.
    private func applyAppearance() {
        let style: UIUserInterfaceStyle = appearance == "dark" ? .dark : appearance == "light" ? .light : .unspecified
        for case let scene as UIWindowScene in UIApplication.shared.connectedScenes {
            scene.windows.forEach { $0.overrideUserInterfaceStyle = style }
        }
    }
}

@MainActor
enum Startup {
    case ready(Auth, AppModel)
    case failed(String)

    static func load() -> Startup {
        let store = KeychainStore(service: "\(Bundle.main.bundleIdentifier ?? "com.andyjmorgan.outpost").outpost")
        Identity.forgetEverythingOnFreshInstall(in: store)
        do {
            let identity = try Identity.loadOrCreate(in: store)
            let server = Transport.savedServer
            let auth = Auth(server: server, identity: identity, store: store)
            let transport = Transport(identity: identity, pins: PinStore(store: store), server: server,
                                      accessToken: { try await auth.accessToken() }, identityToken: { try await auth.idToken() })
            auth.willSignOut = { await PushNotifications.shared.signOut() }
            return .ready(auth, AppModel(transport: transport))
        } catch let error as IdentityNotStored {
            return .failed(error.message)
        } catch {
            return .failed(IdentityNotStored().message)
        }
    }
}

/// The app's transport for one server. The server URL is a debug field until sign-in and server policy are settled.
@MainActor @Observable
final class Transport {
    let identity: Identity
    let pins: PinStore
    private(set) var server: URL
    private(set) var manager: ConnectionManager
    let toasts = ToastCenter()
    private var toastTask: Task<Void, Never>?

    /// Saved per device. Debug builds start on this Mac's dev relay; TestFlight builds on the hosted server.
    static var savedServer: URL {
        if let saved = UserDefaults.standard.string(forKey: "outpost.server"), saved != legacyServer,
           let url = URL(string: saved) { return url }
        #if DEBUG
        return URL(string: "http://127.0.0.1:18080")!
        #else
        return URL(string: "https://dash.agentoutpost.app")!
        #endif
    }

    private static let legacyServer = "https://outpost.andrewmorgan.ai"

    private let accessToken: @Sendable () async throws -> String
    private let identityToken: @Sendable () async throws -> String

    init(identity: Identity, pins: PinStore, server: URL,
         accessToken: @escaping @Sendable () async throws -> String,
         identityToken: @escaping @Sendable () async throws -> String) {
        self.identity = identity
        self.pins = pins
        self.server = server
        self.accessToken = accessToken
        self.identityToken = identityToken
        manager = Self.makeManager(server: server, identity: identity, pins: pins, accessToken: accessToken, identityToken: identityToken)
        listen()
    }

    var relay: RelayAPI { RelayAPI(server: server, accessToken: accessToken) }

    private static func makeManager(server: URL, identity: Identity, pins: PinStore,
                                    accessToken: @escaping @Sendable () async throws -> String,
                                    identityToken: @escaping @Sendable () async throws -> String) -> ConnectionManager {
        ConnectionManager.live(server: server, relay: RelayAPI(server: server, accessToken: accessToken),
                               identity: identity, pins: pins, identityToken: identityToken)
    }

    private func listen() {
        toastTask?.cancel()
        let manager = manager
        toastTask = Task { [weak self] in
            for await event in manager.toasts {
                self?.apply(event)
            }
        }
    }

    private func apply(_ event: ToastEvent) {
        let manager = manager
        toasts.apply(event) { hostId in Task { await manager.retry(hostId) } }
    }
}
