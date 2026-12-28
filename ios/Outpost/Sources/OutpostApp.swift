import OutpostModel
import OutpostTransport
import SwiftUI

@main
struct OutpostApp: App {
    @UIApplicationDelegateAdaptor(NotificationTapDelegate.self) private var notifications
    @State private var startup = Startup.load()
    @Environment(\.scenePhase) private var scenePhase

    @AppStorage("outpost.appearance") private var appearance = "system"

    var body: some Scene {
        WindowGroup {
            ThemedRoot {
                switch startup {
                case .ready(let auth, let account):
                    AuthGate(auth: auth, app: account.app)
                        .id(ObjectIdentifier(account.app))
                        .environment(auth)
                        .environmentObject(notifications)
                case .failed(let message):
                    ContentUnavailableView("Outpost", systemImage: "exclamationmark.triangle", description: Text(message))
                }
            }
            .modifier(LinkConfirmation())
            .background(KeyboardDismissal())
            .onAppear { applyAppearance() }
            .onChange(of: appearance) { applyAppearance() }
            .onChange(of: scenePhase) { _, phase in
                if phase == .active, case .failed = startup { startup = Startup.load() }
            }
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
    case ready(Auth, Account)
    case failed(String)

    static func load() -> Startup {
        let store = KeychainStore(service: "\(Bundle.main.bundleIdentifier ?? "com.andyjmorgan.outpost").outpost")
        Identity.forgetEverythingOnFreshInstall(in: store)
        do {
            let identity = try Identity.loadOrCreate(in: store)
            let server = Transport.savedServer
            let auth = Auth(server: server, identity: identity, store: store)
            let account = Account {
                AppModel(transport: Transport(identity: identity, pins: PinStore(store: store), server: Transport.savedServer,
                                              accessToken: { try await auth.accessToken() },
                                              identityToken: { try await auth.idToken() }),
                         account: { auth.state == .dev ? "dev" : auth.subject })
            }
            auth.willSignOut = {
                await AppPresence.shared.signOut()
                await PushNotifications.shared.signOut(relay: account.app.transport.relay)
                await account.restart()
            }
            return .ready(auth, account)
        } catch let error as IdentityNotStored {
            return .failed(error.message)
        } catch {
            return .failed(IdentityNotStored().message)
        }
    }
}

/// One signed-in account's app state. Sign-out throws it away whole, so no store or connection outlives the account.
@MainActor @Observable
final class Account {
    private(set) var app: AppModel
    @ObservationIgnored private let make: () -> AppModel

    init(make: @escaping () -> AppModel) {
        self.make = make
        app = make()
    }

    func restart() async {
        await app.end()
        app = make()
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

    private(set) var openCodeOn = false
    private(set) var piOn = false
    /// The cli_auto_update Labs switch: a machine's Software list offers Update CLIs when idle.
    private(set) var cliAutoUpdateOn = false

    func refreshHarnessFeatures() async {
        openCodeOn = await relay.feature("opencode")
        piOn = await relay.feature("pi")
        cliAutoUpdateOn = await relay.feature("cli_auto_update")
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
