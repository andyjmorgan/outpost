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
    private var pins: [String: PinnedHost]

    public init(store: SecureStore) {
        self.store = store
        let saved = (try? store.read(StoreAccount.pins)).flatMap { try? JSONDecoder().decode([PinnedHost].self, from: $0) }
        pins = Dictionary((saved ?? []).map { ($0.hostId, $0) }, uniquingKeysWith: { $1 })
    }

    public func pin(for hostId: String) -> PinnedHost? { pins[hostId] }

    public var all: [PinnedHost] { pins.values.sorted { $0.hostId < $1.hostId } }

    public func pin(_ host: PinnedHost) throws {
        pins[host.hostId] = host
        try save()
    }

    public func unpin(_ hostId: String) throws {
        guard pins.removeValue(forKey: hostId) != nil else { return }
        try save()
    }

    /// Drops pins for machines no longer on the account.
    public func prune(keeping listed: Set<String>) throws {
        let before = pins.count
        pins = pins.filter { listed.contains($0.key) }
        if pins.count != before { try save() }
    }

    private func save() throws {
        try store.write(StoreAccount.pins, JSONEncoder().encode(all))
    }
}
