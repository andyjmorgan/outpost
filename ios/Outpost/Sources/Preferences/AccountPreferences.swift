import Foundation
import Observation
import OutpostTransport

/// The account's preferences, kept on the server so they follow the user to every device.
/// Read anywhere through `app.preferences`; every change saves one key, optimistically.
@MainActor @Observable
final class AccountPreferences {
    struct Backend: Sendable {
        var load: @Sendable () async throws -> [String: JSONValue]
        var save: @Sendable ([String: JSONValue]) async throws -> [String: JSONValue]
    }

    private(set) var values: [String: JSONValue] {
        didSet { persist() }
    }
    private(set) var isLoaded = false
    @ObservationIgnored private var changes = 0
    @ObservationIgnored private let backend: Backend
    @ObservationIgnored private let cached: Bool

    static let cacheKey = "outpost.preferences"

    /// `cached`: the last document is kept on this device for the first frame.
    init(backend: Backend, values: [String: JSONValue]? = nil, cached: Bool = true) {
        self.backend = backend
        self.cached = cached
        self.values = values ?? (cached ? Self.readCache() : nil) ?? ["defaultMode": "full-access"]
    }

    convenience init(transport: Transport) {
        self.init(backend: Backend(load: { try await transport.relay.preferences() },
                                   save: { try await transport.relay.savePreferences($0) }))
    }

    // MARK: Values

    var defaultMode: String { string("defaultMode") ?? "full-access" }
    var defaultHarness: String { string("defaultHarness") ?? "claude" }
    var quiet: Bool { bool("quiet") != false }
    var workPhrases: Bool { bool("workPhrases") != false }
    var followUp: String { string("followUp") == "queue" ? "queue" : "steer" }
    var shapeTelemetry: Bool { bool("shapeTelemetry") == true }
    var mcp: Bool { bool("mcp") == true }
    var mcpSteer: Bool { mcp && bool("mcpSteer") == true }
    var mcpRevision: Int { values["mcpRevision"]?.intValue ?? 0 }
    /// The named agent that may decide a question once it is handed one: its machine and chat, never its name.
    var questionDelegate: (hostId: String, sessionId: String)? {
        guard let hostId = values["questionDelegate"]?["hostId"]?.stringValue,
              let sessionId = values["questionDelegate"]?["sessionId"]?.stringValue else { return nil }
        return (hostId, sessionId)
    }

    /// Activity's layout: by status or by the person's groups.
    var activityByGroups: Bool { values["activity"]?["groupBy"]?.stringValue == "groups" }
    var activityCards: Bool { values["activity"]?["view"]?.stringValue == "cards" }

    /// The status sections and "ungrouped" that were folded or opened away from their default. Groups keep their own.
    var activityFolded: [String: Bool] {
        guard case .object(let folded)? = values["activity"]?["folded"] else { return [:] }
        return folded.reduce(into: [:]) { out, entry in
            if ["active", "idle", "complete", "ungrouped"].contains(entry.key), case .bool(let on) = entry.value { out[entry.key] = on }
        }
    }

    /// Saves the whole layout, as the web does, so one device's change never drops another key.
    func setActivity(byGroups: Bool? = nil, cards: Bool? = nil, folded: [String: Bool]? = nil) async throws {
        let layout: JSONValue = .object([
            "groupBy": .string((byGroups ?? activityByGroups) ? "groups" : "status"),
            "view": .string((cards ?? activityCards) ? "cards" : "rows"),
            "folded": .object((folded ?? activityFolded).mapValues { .bool($0) }),
        ])
        try await save(["activity": layout])
    }

    /// The model last picked for `harness` in the new-session dialog; nil is the agent's own default.
    func defaultModel(for harness: String) -> String? {
        values["defaultModel"]?[harness]?.stringValue.flatMap { $0.isEmpty ? nil : $0 }
    }

    // MARK: Load and save

    /// Reads the account's document. Answers false when the read failed or a change made here overlapped it,
    /// so a read that started before a change never overwrites that change.
    @discardableResult
    func refresh() async -> Bool {
        let before = changes
        guard let doc = try? await backend.load(), before == changes else { return false }
        values.merge(doc) { $1 }
        isLoaded = true
        return true
    }

    /// Shows `patch` at once, sends only it, and takes the server's whole document back.
    /// On refusal everything returns to what it was before, and the error is rethrown for the caller to show.
    func save(_ patch: [String: JSONValue]) async throws {
        let before = values
        changes += 1
        defer { changes += 1 }
        apply(patch)
        do {
            let doc = try await backend.save(patch)
            values.merge(doc) { $1 }
        } catch {
            values = before
            throw error
        }
    }

    /// Forgets the cached document, for sign-out.
    func clear() {
        values = ["defaultMode": "full-access"]
        isLoaded = false
        if cached { UserDefaults.standard.removeObject(forKey: Self.cacheKey) }
    }

    private func apply(_ patch: [String: JSONValue]) {
        var next = values
        for (key, value) in patch {
            if value == .null { next.removeValue(forKey: key) } else { next[key] = value }
        }
        values = next
    }

    private func string(_ key: String) -> String? { values[key]?.stringValue }

    private func bool(_ key: String) -> Bool? {
        if case .bool(let b)? = values[key] { b } else { nil }
    }

    // MARK: Device cache

    private func persist() {
        guard cached else { return }
        let defaults = UserDefaults.standard
        if let data = try? JSONEncoder().encode(values) { defaults.set(data, forKey: Self.cacheKey) }
    }

    static func forgetCache() {
        UserDefaults.standard.removeObject(forKey: cacheKey)
    }

    private static func readCache() -> [String: JSONValue]? {
        guard let data = UserDefaults.standard.data(forKey: cacheKey) else { return nil }
        return try? JSONDecoder().decode([String: JSONValue].self, from: data)
    }
}
