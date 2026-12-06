import Foundation
import Testing
@testable import OutpostTransport

/// A Keychain that refuses every read until it is unlocked, as before first unlock.
final class LockedStore: SecureStore, @unchecked Sendable {
    let inner = MemoryStore()
    private let lock = NSLock()
    private var locked = true
    private(set) var writes = 0

    func unlock() { lock.withLock { locked = false } }
    private var isLocked: Bool { lock.withLock { locked } }

    func read(_ account: String) throws -> Data? {
        if isLocked { throw KeychainError(status: errSecInteractionNotAllowed) }
        return try inner.read(account)
    }
    func write(_ account: String, _ value: Data) throws {
        if isLocked { throw KeychainError(status: errSecInteractionNotAllowed) }
        lock.withLock { writes += 1 }
        try inner.write(account, value)
    }
    func delete(_ account: String) throws {
        if isLocked { throw KeychainError(status: errSecInteractionNotAllowed) }
        try inner.delete(account)
    }
}

struct SecureStoreTests {
    @Test func aKeyThatCannotBeReadIsNeverReplaced() throws {
        let store = LockedStore()
        let original = Identity()
        try store.inner.write(StoreAccount.identity, original.rawPrivateKey)
        #expect(throws: IdentityNotStored.self) { try Identity.loadOrCreate(in: store) }
        #expect(store.writes == 0)
        store.unlock()
        #expect(try Identity.loadOrCreate(in: store).publicKey == original.publicKey)
    }

    @Test func aLockedKeychainIsNotWipedAsAFreshInstall() throws {
        let store = LockedStore()
        try store.inner.write(StoreAccount.identity, Identity().rawPrivateKey)
        let defaults = try #require(UserDefaults(suiteName: "outpost.tests.\(UUID().uuidString)"))
        Identity.forgetEverythingOnFreshInstall(in: store, defaults: defaults)
        #expect(try store.inner.read(StoreAccount.identity) != nil)
        #expect(!defaults.bool(forKey: "outpost.installed.v1"))
    }

    @Test func pinsUnreadableAtLaunchAreNotOverwritten() async throws {
        let store = LockedStore()
        let kept = PinnedHost(hostId: "a", hostKey: "aa", name: "", pairedAt: "x")
        try store.inner.write(StoreAccount.pins, JSONEncoder().encode([kept]))
        let pins = PinStore(store: store)
        await #expect(throws: KeychainError.self) { try await pins.pin(for: "a") }
        await #expect(throws: KeychainError.self) {
            try await pins.pin(PinnedHost(hostId: "b", hostKey: "bb", name: "", pairedAt: "x"))
        }
        store.unlock()
        try await pins.pin(PinnedHost(hostId: "b", hostKey: "bb", name: "", pairedAt: "x"))
        #expect(try await pins.all.map(\.hostId) == ["a", "b"])
    }
}
