import Foundation

/// What this device keeps for the signed-in account outside the Keychain, removed at sign-out.
public enum LocalAccountData {
    public static let keys = ["outpost.drafts", "outpost.lastFolder", "outpost.machineNames", "outpost.dismissedLinks"]

    public static func forget(defaults: UserDefaults = .standard,
                              caches: URL = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]) {
        keys.forEach(defaults.removeObject(forKey:))
        let diagrams = caches.appending(path: "Diagrams")
        for file in (try? FileManager.default.contentsOfDirectory(at: diagrams, includingPropertiesForKeys: nil)) ?? [] {
            try? FileManager.default.removeItem(at: file)
        }
    }
}
