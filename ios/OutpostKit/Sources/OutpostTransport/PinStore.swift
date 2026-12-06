import Foundation

/// A machine key trusted on first use.
public struct PinnedHost: Codable, Equatable, Sendable {
    public let hostId: String
    public let hostKey: String
    public let name: String
    public let pairedAt: String
}

public actor PinStore {
    private let store: SecureStore
    private var loaded: [String: PinnedHost]?

    public init(store: SecureStore) {
        self.store = store
        loaded = try? Self.read(store)
    }

    /// nil when the Keychain can't be read yet: pins are never rebuilt from nothing over ones that may exist.
    private static func read(_ store: SecureStore) throws -> [String: PinnedHost] {
        let saved = try store.read(StoreAccount.pins).flatMap { try? JSONDecoder().decode([PinnedHost].self, from: $0) }
        return Dictionary((saved ?? []).map { ($0.hostId, $0) }, uniquingKeysWith: { $1 })
    }

    private var pins: [String: PinnedHost] {
        get throws {
            if let loaded { return loaded }
            let fresh = try Self.read(store)
            loaded = fresh
            return fresh
        }
    }

    public func pin(for hostId: String) throws -> PinnedHost? { try pins[hostId] }

    public var all: [PinnedHost] { get throws { try pins.values.sorted { $0.hostId < $1.hostId } } }

    public func pin(_ host: PinnedHost) throws {
        var next = try pins
        next[host.hostId] = host
        try save(next)
    }

    public func unpin(_ hostId: String) throws {
        var next = try pins
        guard next.removeValue(forKey: hostId) != nil else { return }
        try save(next)
    }

    private func save(_ next: [String: PinnedHost]) throws {
        try store.write(StoreAccount.pins, JSONEncoder().encode(next.values.sorted { $0.hostId < $1.hostId }))
        loaded = next
    }
}
