import CryptoKit
import Foundation
import Observation

/// Up to three agents shown above Activity. Kept on this device only, one list per account.
@MainActor @Observable
final class FavoriteAgents {
    static let limit = 3

    private(set) var ids: [String] = []
    @ObservationIgnored private var key: String?

    static func id(hostId: String, sessionId: String) -> String { hostId + "/" + sessionId }

    func use(account: String?) {
        key = account.map { account in
            "outpost.favoriteAgents." + SHA256.hash(data: Data(account.utf8)).prefix(8).map { String(format: "%02x", $0) }.joined()
        }
        ids = key.flatMap { UserDefaults.standard.stringArray(forKey: $0) } ?? []
    }

    func contains(_ id: String) -> Bool { ids.contains(id) }

    /// False when the list is already full and `id` is not in it.
    @discardableResult
    func toggle(_ id: String) -> Bool {
        if let index = ids.firstIndex(of: id) {
            ids.remove(at: index)
        } else {
            guard ids.count < Self.limit else { return false }
            ids.append(id)
        }
        if let key { UserDefaults.standard.set(ids, forKey: key) }
        return true
    }
}
