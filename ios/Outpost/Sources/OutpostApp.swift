import OutpostTransport
import SwiftUI

@main
struct OutpostApp: App {
    @State private var startup = Startup.load()
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        WindowGroup {
            switch startup {
            case .ready(let transport):
                TransportCheckView(transport: transport)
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
    private(set) var toasts: [Toast] = []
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
        toasts = []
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
        switch event {
        case .show(let toast):
            toasts.removeAll { $0.id == toast.id }
            toasts.append(toast)
            if let duration = toast.duration {
                Task { [weak self] in
                    try? await Task.sleep(for: duration)
                    self?.toasts.removeAll { $0 == toast }
                }
            }
        case .dismiss(let id):
            toasts.removeAll { $0.id == id }
        }
    }

    func dismiss(_ toast: Toast) {
        toasts.removeAll { $0.id == toast.id }
    }
}
