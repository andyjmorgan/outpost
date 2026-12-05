import CryptoKit
import Foundation
import Observation
import OutpostModel
import OutpostTransport

/// Device-local stars from earlier builds, waiting for their home machines to support the import.
@MainActor @Observable
final class FavoriteAgents {
    private var pending: [String] = []

    func contains(_ row: ActivityRow) -> Bool {
        guard let agent = row.session.agent else { return false }
        return agent.favoritedAt != nil || (agent.favoriteCleared != true && pending.contains(row.id))
    }

    func shortcuts(in agents: [ActivityRow]) -> [ActivityRow] {
        let starred = agents.compactMap { row -> (row: ActivityRow, at: Date)? in
            guard let stamp = row.session.agent?.favoritedAt, let at = Timestamp.parse(stamp) else { return nil }
            return (row, at)
        }.sorted { a, b in
            a.at == b.at ? a.row.id < b.row.id : a.at > b.at
        }.map { $0.row }
        let legacy = pending.compactMap { id in
            agents.first { $0.id == id && $0.session.agent?.favoritedAt == nil && $0.session.agent?.favoriteCleared != true }
        }
        return Array((starred + legacy).prefix(3))
    }

    func migrate(account: String?, hosts: [String], manager: ConnectionManager) async {
        guard let account else { pending = []; return }
        let key = "outpost.favoriteAgents." + SHA256.hash(data: Data(account.utf8)).prefix(8).map { String(format: "%02x", $0) }.joined()
        let defaults = UserDefaults.standard
        pending = defaults.stringArray(forKey: key) ?? []
        // Import in reverse so the original first shortcut receives the most recent timestamp.
        while !Task.isCancelled {
            var retry = false
            for id in pending.reversed() {
                guard !Task.isCancelled else { return }
                guard let host = hosts.first(where: { id.hasPrefix($0 + "/") }) else { continue }
                let params = AgentsSetFavoriteParams(sessionId: String(id.dropFirst(host.count + 1)), action: "import")
                do {
                    _ = try await manager.connect(host).call(HostMethods.agentsSetFavorite, params)
                } catch let error as RpcError where error.code == 404 {
                    // This capable host no longer has the named agent.
                } catch {
                    retry = true
                    continue
                }
                guard !Task.isCancelled else { return }
                pending = (defaults.stringArray(forKey: key) ?? []).filter { $0 != id }
                if pending.isEmpty { defaults.removeObject(forKey: key) } else { defaults.set(pending, forKey: key) }
            }
            guard retry else { return }
            try? await Task.sleep(for: .seconds(30))
        }
    }
}
