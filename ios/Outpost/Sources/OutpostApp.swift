import OutpostTransport
import SwiftUI

@main
struct OutpostApp: App {
    @State private var startup = Startup.load()
    @Environment(\.scenePhase) private var scenePhase

    @AppStorage("outpost.palette") private var palette = OutpostPalette.outpost
    @AppStorage("outpost.appearance") private var appearance = "system"

    var body: some Scene {
        WindowGroup {
            ThemedRoot(palette: palette) {
                GeometryReader { geometry in
                    Group {
                        switch startup {
                        case .ready(let transport):
                            DebugRoot(transport: transport)
                                .overlay(alignment: .top) { OPToastOverlay(center: transport.toasts) }
                                .onChange(of: scenePhase) { _, phase in
                                    Task {
                                        if phase == .active { await transport.manager.wake() }
                                        if phase == .background { await transport.manager.suspend() }
                                    }
                                }
                        case .failed(let message):
                            ContentUnavailableView("Outpost", systemImage: "exclamationmark.triangle", description: Text(message))
                        }
                    }
                    .environment(\.layoutIsRegular, geometry.size.width >= 768)
                }
            }
            .preferredColorScheme(appearance == "dark" ? .dark : appearance == "light" ? .light : nil)
        }
    }
}

@MainActor
enum Startup {
    case ready(Transport)
    case failed(String)

    static func load() -> Startup {
        let store = KeychainStore(service: "\(Bundle.main.bundleIdentifier ?? "com.andyjmorgan.outpost").outpost")
        Identity.forgetEverythingOnFreshInstall(in: store)
        do {
            let identity = try Identity.loadOrCreate(in: store)
            return .ready(Transport(identity: identity, pins: PinStore(store: store)))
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

    init(identity: Identity, pins: PinStore, server: URL = URL(string: "http://127.0.0.1:18080")!) {
        self.identity = identity
        self.pins = pins
        self.server = server
        manager = Self.makeManager(server: server, identity: identity, pins: pins)
        listen()
    }

    func use(server: URL) {
        guard server != self.server else { return }
        self.server = server
        manager = Self.makeManager(server: server, identity: identity, pins: pins)
        listen()
    }

    var relay: RelayAPI { RelayAPI(server: server, accessToken: { "dev" }) }

    private static func makeManager(server: URL, identity: Identity, pins: PinStore) -> ConnectionManager {
        ConnectionManager.live(server: server, relay: RelayAPI(server: server, accessToken: { "dev" }),
                               identity: identity, pins: pins, identityToken: { identity.keyNonce })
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

/// Debug-only screens until the shell exists (slice 4).
struct DebugRoot: View {
    let transport: Transport

    var body: some View {
        TabView {
            Tab("Transport", systemImage: "network") { TransportCheckView(transport: transport) }
            Tab("Design", systemImage: "paintpalette") { DesignCatalogView() }
        }
    }
}
