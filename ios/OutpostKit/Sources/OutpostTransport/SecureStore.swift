import Foundation
import Security

/// Small secrets by account name. The Keychain in the app, memory in tests.
public protocol SecureStore: Sendable {
    func read(_ account: String) throws -> Data?
    func write(_ account: String, _ value: Data) throws
    func delete(_ account: String) throws
}

public struct KeychainError: Error, Equatable, Sendable {
    public let status: OSStatus
}

/// Generic-password items, this device only and never synchronised: the device key is the device's identity
/// to every machine, so it must not follow a backup or iCloud Keychain to another device.
public struct KeychainStore: SecureStore {
    public let service: String

    public init(service: String) {
        self.service = service
    }

    private func query(_ account: String) -> [String: Any] {
        [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecUseDataProtectionKeychain as String: true,
        ]
    }

    public func read(_ account: String) throws -> Data? {
        var q = query(account)
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var out: CFTypeRef?
        let status = SecItemCopyMatching(q as CFDictionary, &out)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess else { throw KeychainError(status: status) }
        return out as? Data
    }

    public func write(_ account: String, _ value: Data) throws {
        let attributes: [String: Any] = [
            kSecValueData as String: value,
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
            kSecAttrSynchronizable as String: false,
        ]
        var status = SecItemUpdate(query(account) as CFDictionary, attributes as CFDictionary)
        if status == errSecItemNotFound {
            status = SecItemAdd(query(account).merging(attributes) { $1 } as CFDictionary, nil)
        }
        guard status == errSecSuccess else { throw KeychainError(status: status) }
    }

    public func delete(_ account: String) throws {
        let status = SecItemDelete(query(account) as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else { throw KeychainError(status: status) }
    }
}

public final class MemoryStore: SecureStore, @unchecked Sendable {
    private let lock = NSLock()
    private var items: [String: Data] = [:]

    public init() {}

    public func read(_ account: String) throws -> Data? { lock.withLock { items[account] } }
    public func write(_ account: String, _ value: Data) throws { lock.withLock { items[account] = value } }
    public func delete(_ account: String) throws { _ = lock.withLock { items.removeValue(forKey: account) } }
}

public enum StoreAccount {
    public static let identity = "noise-identity-v1"
    public static let pins = "pinned-hosts-v1"
    public static let tokens = "oidc-tokens-v1"
    static let all = [identity, pins, tokens]
}

/// Outpost could not keep its key. Start-up fails rather than run with a key that is lost on relaunch.
public struct IdentityNotStored: Error, Equatable, Sendable {
    public let message = "Outpost could not start: this device will not store its security key."
    public init() {}
}

extension Identity {
    /// Loads the device key, creating it on first use. A key is kept only if it reads back unchanged.
    public static func loadOrCreate(in store: SecureStore) throws -> Identity {
        let saved: Data?
        do { saved = try store.read(StoreAccount.identity) } catch { throw IdentityNotStored() }
        if let saved {
            guard let identity = try? Identity(rawPrivateKey: saved) else { throw IdentityNotStored() }
            return identity
        }
        let identity = Identity()
        do {
            try store.write(StoreAccount.identity, identity.rawPrivateKey)
            guard let back = try store.read(StoreAccount.identity),
                  try Identity(rawPrivateKey: back).publicKey == identity.publicKey else { throw IdentityNotStored() }
        } catch {
            throw IdentityNotStored()
        }
        return identity
    }

    /// Keychain items outlive the app, so a fresh install clears them and is a new client, like clearing site data.
    public static func forgetEverythingOnFreshInstall(in store: SecureStore, defaults: UserDefaults = .standard) {
        let marker = "outpost.installed.v1"
        guard !defaults.bool(forKey: marker) else { return }
        // Before first unlock UserDefaults reads empty too; a Keychain that can't be read is not a fresh install.
        do { _ = try store.read(StoreAccount.identity) } catch { return }
        for account in StoreAccount.all { try? store.delete(account) }
        defaults.set(true, forKey: marker)
    }
}
