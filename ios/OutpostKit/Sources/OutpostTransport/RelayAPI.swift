import Foundation

public struct ServerConfig: Codable, Equatable, Sendable {
    private let relayDev: Bool
    public let issuer: String?
    public let clientId: String?
    public let authorizationEndpoint: String?
    public let endSessionEndpoint: String?

    /// The relay is untrusted: only a debug build skips sign-in on its say-so.
    public var dev: Bool {
        #if DEBUG
        relayDev
        #else
        false
        #endif
    }

    enum CodingKeys: String, CodingKey {
        case relayDev = "dev"
        case issuer, clientId, authorizationEndpoint, endSessionEndpoint
    }
}

public struct TimerSummary: Codable, Equatable, Sendable {
    public let device: String
    public let count: Int
    public let nextAt: String

    public init(device: String, count: Int, nextAt: String) {
        self.device = device
        self.count = count
        self.nextAt = nextAt
    }
}

public struct RelayHost: Codable, Equatable, Sendable {
    public let hostId: String
    public let name: String?
    public let os: String?
    public let arch: String?
    public let agentVersion: String?
    public let enrolledAt: String
    public let online: Bool
    public let connectedAt: String?
    public let hostKey: String?
    /// The owner's rename, kept by the server for the account.
    public var displayName: String? = nil
    /// What this machine's agents may do on the account's other machines: view, steer or terminal.
    public var level: String? = nil
    /// Where the level stands: waiting, update, changed or applied.
    public var access: String? = nil

    /// Two levels now: an older relay's terminal is steer, which includes it.
    public var steers: Bool { level == "steer" || level == "terminal" }

    /// A machine listed online without a key is treated as offline.
    public var dialableKey: Data? {
        guard online, let hostKey else { return nil }
        return Data(hex: hostKey, byteCount: 32)
    }
}

private extension Array where Element == String {
    var splitQuery: (String, String?) { (first ?? "", count > 1 ? self[1] : nil) }
}

extension CharacterSet {
    /// A query value's characters: the query set without the separators a value must not carry raw.
    static let urlQueryValueAllowed = CharacterSet.urlQueryAllowed.subtracting(CharacterSet(charactersIn: "&+=?#/"))
}

/// A per-user feature switch, as Preferences → Labs offers it (/api/v1/features/options).
public struct FeatureOption: Codable, Equatable, Sendable, Identifiable {
    public let name: String
    public let label: String
    public let description: String?
    public let perUser: Bool
    public let enabledByDefault: Bool
    /// The apps read it when they start: a change shows after a relaunch.
    public let reload: Bool?
    /// Whether it is on for this account.
    public var on: Bool
    /// What the account chose; nil while it is left at the default.
    public var choice: Bool?

    public var id: String { name }

    public init(name: String, label: String, description: String? = nil, perUser: Bool = true, enabledByDefault: Bool = false,
                reload: Bool? = nil, on: Bool, choice: Bool? = nil) {
        self.name = name
        self.label = label
        self.description = description
        self.perUser = perUser
        self.enabledByDefault = enabledByDefault
        self.reload = reload
        self.on = on
        self.choice = choice
    }
}

/// The account's GitHub sign-in, which the server keeps.
public struct GitHubStatus: Codable, Equatable, Sendable {
    /// The server has an OAuth app set up.
    public let available: Bool
    public let connected: Bool
    public let needsReconnect: Bool?
    public let login: String?
    public let connectedAt: String?

    /// Whether the account has the GitHub integration set up on this server (connected or awaiting reconnect).
    public var enabled: Bool { available && (connected || needsReconnect == true) }

    public init(available: Bool, connected: Bool, needsReconnect: Bool? = nil, login: String? = nil, connectedAt: String? = nil) {
        self.available = available
        self.connected = connected
        self.needsReconnect = needsReconnect
        self.login = login
        self.connectedAt = connectedAt
    }
}

public struct GitHubRepo: Codable, Equatable, Sendable, Identifiable {
    public let fullName: String
    public let defaultBranch: String
    public let `private`: Bool
    public let description: String?
    public let pushedAt: String
    public var id: String { fullName }

    public init(fullName: String, defaultBranch: String, private: Bool, description: String? = nil, pushedAt: String) {
        self.fullName = fullName
        self.defaultBranch = defaultBranch
        self.private = `private`
        self.description = description
        self.pushedAt = pushedAt
    }
}

/// A relay REST call answered with a status the caller must react to.
/// One of the person's groups on Activity.
public struct ActivityGroup: Codable, Equatable, Sendable, Identifiable {
    public let id: String
    public var name: String
    public var revision: String
    public var createdAt: String
    public var updatedAt: String
    /// Folded on every device; nil is the apps' default (folded while nothing in it is open).
    public var folded: Bool?

    public init(id: String, name: String, revision: String = "", createdAt: String = "", updatedAt: String = "", folded: Bool? = nil) {
        self.id = id
        self.name = name
        self.revision = revision
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.folded = folded
    }
}

public struct ActivityGroupMember: Codable, Equatable, Sendable {
    public let groupId: String
    public let hostId: String
    public let sessionId: String

    public init(groupId: String, hostId: String, sessionId: String) {
        self.groupId = groupId
        self.hostId = hostId
        self.sessionId = sessionId
    }
}

public struct ActivityGroups: Codable, Equatable, Sendable {
    public var groups: [ActivityGroup]
    public var members: [ActivityGroupMember]

    public init(groups: [ActivityGroup], members: [ActivityGroupMember]) {
        self.groups = groups
        self.members = members
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        groups = try c.decodeIfPresent([ActivityGroup].self, forKey: .groups) ?? []
        members = try c.decodeIfPresent([ActivityGroupMember].self, forKey: .members) ?? []
    }
}

public struct RelayStatusError: Error, Equatable, Sendable {
    public let status: Int
    public let body: String
}

/// Typed relay REST calls. Adds the bearer; never retries.
/// Field names and value types only, never a value.
public struct ReportedShape: Codable, Equatable, Sendable, Identifiable {
    public let id: String
    public let `where`: String
    public let shape: JSONValue
    public let count: Int?

    public init(id: String, where: String, shape: JSONValue, count: Int? = nil) {
        self.id = id
        self.where = `where`
        self.shape = shape
        self.count = count
    }
}

public actor RelayAPI {
    public let server: URL
    private let accessToken: @Sendable () async throws -> String
    private let session: URLSession

    public init(server: URL, accessToken: @escaping @Sendable () async throws -> String) {
        self.init(server: server, accessToken: accessToken, config: .ephemeral)
    }

    init(server: URL, accessToken: @escaping @Sendable () async throws -> String, config: URLSessionConfiguration) {
        self.server = server
        self.accessToken = accessToken
        config.urlCache = nil
        config.httpCookieStorage = nil
        config.timeoutIntervalForRequest = 15
        session = URLSession(configuration: config)
    }

    public static func config(server: URL) async throws -> ServerConfig {
        let (data, response) = try await URLSession.shared.data(from: server.appending(path: "api/v1/config"))
        try check(response, data)
        return try JSONDecoder().decode(ServerConfig.self, from: data)
    }

    /// The feature switches, before sign-in: the relay serves them to anyone.
    public static func features(server: URL) async throws -> [String: Bool] {
        let (data, response) = try await URLSession.shared.data(from: server.appending(path: "api/v1/features"))
        try check(response, data)
        return try JSONDecoder().decode([String: Bool].self, from: data)
    }

    public func hosts() async throws -> [RelayHost] {
        struct Body: Decodable { let hosts: [RelayHost] }
        let data = try await request("GET", "api/v1/hosts", timeout: 6)
        return try JSONDecoder().decode(Body.self, from: data).hosts
    }

    /// A single-use ticket for the client socket (docs/contract.md section 14).
    public func ticket() async throws -> String {
        struct Body: Decodable { let ticket: String }
        return try JSONDecoder().decode(Body.self, from: try await request("POST", "api/v2/ws-ticket",
                                                                                  headers: ["X-Outpost-Client": "ios"])).ticket
    }

    /// The server's feature switches for this account, its own opt-ins and opt-outs included; anything absent is off.
    public func features() async throws -> [String: Bool] {
        try JSONDecoder().decode([String: Bool].self, from: try await request("GET", "api/v1/features", timeout: 6))
    }

    /// How many timers the server holds for each machine and when the next is due: all it knows of their schedules, wakes and reminders.
    public func timers() async throws -> [TimerSummary] {
        struct Body: Decodable { let machines: [TimerSummary] }
        return try JSONDecoder().decode(Body.self, from: try await request("GET", "api/v1/timers", timeout: 6)).machines
    }

    /// Whether one switch is on for this account. Off when the server cannot be asked.
    public func feature(_ name: String) async -> Bool {
        (try? await features())?[name] == true
    }

    /// The per-user switches this account may opt in to or out of.
    public func featureOptions() async throws -> [FeatureOption] {
        struct Body: Decodable { let features: [FeatureOption]? }
        return try JSONDecoder().decode(Body.self, from: try await request("GET", "api/v1/features/options", timeout: 6)).features ?? []
    }

    /// Opts in (true), out (false), or back to the default (nil); answers with the options as they now are.
    public func setFeatureOption(_ name: String, on: Bool?) async throws -> [FeatureOption] {
        struct Body: Decodable { let features: [FeatureOption]? }
        let payload = on.map { #"{"on":\#($0)}"# } ?? #"{"on":null}"#
        let path = "api/v1/features/options/" + (name.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? name)
        return try JSONDecoder().decode(Body.self, from: try await request("PUT", path, body: Data(payload.utf8))).features ?? []
    }

    /// Says whether someone is using this app, as a lease the server keeps for 45 seconds
    /// (PresenceReporter). `client` names this install. Away gives the lease up.
    public func putPresence(client: UUID, active: Bool) async throws {
        struct Body: Encodable { let client: String; let kind: String; let state: String }
        let body = try JSONEncoder().encode(Body(client: client.uuidString.lowercased(), kind: "ios",
                                                 state: active ? "active" : "away"))
        _ = try await request("PUT", "api/v1/presence", timeout: 6, body: body)
    }

    /// Registers, or refreshes, this install's APNs token for the signed-in account.
    public func registerPush(installation: UUID, token: String, environment: String, kinds: [String]? = nil) async throws {
        struct Body: Encodable { let token: String; let environment: String; let kinds: [String]? }
        let body = try JSONEncoder().encode(Body(token: token, environment: environment, kinds: kinds))
        _ = try await request("PUT", "api/v1/push/installations/" + installation.uuidString.lowercased(), body: body)
    }

    public func unregisterPush(installation: UUID) async throws {
        _ = try await request("DELETE", "api/v1/push/installations/" + installation.uuidString.lowercased(), timeout: 6)
    }

    public func githubStatus() async throws -> GitHubStatus {
        try JSONDecoder().decode(GitHubStatus.self, from: try await request("GET", "api/v1/github"))
    }

    /// Forgets the account's GitHub sign-in; false when GitHub did not confirm revoking the grant.
    public func disconnectGitHub() async throws -> Bool {
        struct Body: Decodable { let revoked: Bool }
        return try JSONDecoder().decode(Body.self, from: try await request("DELETE", "api/v1/github")).revoked
    }

    /// Recently pushed repositories, or those matching `query`.
    public func githubRepos(_ query: String = "") async throws -> [GitHubRepo] {
        struct Body: Decodable { let repos: [GitHubRepo] }
        var path = "api/v1/github/repos"
        if !query.isEmpty { path += "?q=" + (query.addingPercentEncoding(withAllowedCharacters: .urlQueryValueAllowed) ?? query) }
        return try JSONDecoder().decode(Body.self, from: try await request("GET", path)).repos
    }

    /// A repository's branches, its default first.
    public func githubBranches(_ repo: String) async throws -> [String] {
        struct Body: Decodable { let branches: [String] }
        let path = "api/v1/github/branches?repo=" + (repo.addingPercentEncoding(withAllowedCharacters: .urlQueryValueAllowed) ?? repo)
        return try JSONDecoder().decode(Body.self, from: try await request("GET", path)).branches
    }

    /// The account's preferences, kept on the server so they follow the user to every device.
    public func preferences() async throws -> [String: JSONValue] {
        try JSONDecoder().decode([String: JSONValue].self, from: try await request("GET", "api/v1/preferences"))
    }

    /// Merges `patch` into the account's preferences; answers with the whole set as stored.
    public func savePreferences(_ patch: [String: JSONValue]) async throws -> [String: JSONValue] {
        let data = try await request("PUT", "api/v1/preferences", body: try JSONEncoder().encode(patch))
        return try JSONDecoder().decode([String: JSONValue].self, from: data)
    }

    /// The account's groups on Activity, in its order, and every membership (section 10b).
    public func groups() async throws -> ActivityGroups {
        try JSONDecoder().decode(ActivityGroups.self, from: try await request("GET", "api/v1/groups", timeout: 6))
    }

    /// Makes a group; a repeat with the same `requestKey` returns the same one.
    public func createGroup(name: String, requestKey: UUID) async throws -> ActivityGroup {
        let body = try JSONEncoder().encode(["requestKey": requestKey.uuidString.lowercased(), "name": name])
        return try JSONDecoder().decode(ActivityGroup.self, from: try await request("POST", "api/v1/groups", body: body))
    }

    public func renameGroup(_ group: ActivityGroup, to name: String) async throws -> ActivityGroup {
        let body = try JSONEncoder().encode(["name": name, "revision": group.revision])
        return try JSONDecoder().decode(ActivityGroup.self, from: try await request("PATCH", "api/v1/groups/" + Self.segment(group.id), body: body))
    }

    public func deleteGroup(_ group: ActivityGroup) async throws {
        _ = try await request("DELETE", "api/v1/groups/" + Self.segment(group.id), body: try JSONEncoder().encode(["revision": group.revision]))
    }

    public func setGroupOrder(_ ids: [String]) async throws {
        _ = try await request("PUT", "api/v1/groups/order", body: try JSONEncoder().encode(["order": ids]))
    }

    /// Folds or opens a group on every device; nil is back to the default.
    public func setGroupFolded(_ id: String, folded: Bool?) async throws {
        let payload = folded.map { #"{"folded":\#($0)}"# } ?? #"{"folded":null}"#
        _ = try await request("PUT", "api/v1/groups/\(Self.segment(id))/folded", body: Data(payload.utf8))
    }

    /// Puts a session in a group, moving it out of any other, or with nil out of its group.
    public func setGroupMember(hostId: String, sessionId: String, groupId: String?) async throws {
        let path = "api/v1/groups/members/\(Self.segment(hostId))/\(Self.segment(sessionId))"
        if let groupId {
            _ = try await request("PUT", path, body: try JSONEncoder().encode(["groupId": groupId]))
        } else {
            _ = try await request("DELETE", path)
        }
    }

    private static func segment(_ s: String) -> String {
        s.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))) ?? s
    }

    /// The outlines of messages a machine could not show that this account has reported.
    public func reportedShapes() async throws -> [ReportedShape] {
        struct List: Decodable { let shapes: [ReportedShape]? }
        return try JSONDecoder().decode(List.self, from: try await request("GET", "api/v1/shapes")).shapes ?? []
    }

    /// Passes a machine's recorded outlines (field names and types, never values) to the server.
    public func reportShapes(agentVersion: String?, shapes: [RecordedShape]) async throws {
        struct Body: Encodable { let agentVersion: String?; let shapes: [RecordedShape] }
        _ = try await request("POST", "api/v1/shapes", body: try JSONEncoder().encode(Body(agentVersion: agentVersion, shapes: shapes)))
    }

    /// Removes a machine from the account and drops its socket. The machine must be enrolled again to come back.
    /// Renames a machine for the account. An empty name goes back to the machine's own.
    public func renameDevice(_ hostId: String, to displayName: String) async throws {
        let id = hostId.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? hostId
        _ = try await request("PATCH", "api/v1/devices/\(id)", body: try JSONEncoder().encode(["displayName": displayName]))
    }

    public func setLevel(_ hostId: String, to level: String) async throws {
        let id = hostId.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? hostId
        _ = try await request("PUT", "api/v1/devices/\(id)/level", body: try JSONEncoder().encode(["level": level == "terminal" ? "steer" : level]))
    }

    public func removeDevice(_ hostId: String) async throws {
        let id = hostId.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? hostId
        _ = try await request("DELETE", "api/v1/devices/\(id)")
    }

    public func deleteAccount() async throws {
        _ = try await request("DELETE", "api/v1/account", timeout: 30)
    }

    private func request(_ method: String, _ path: String, timeout: TimeInterval = 15, body: Data? = nil,
                         headers: [String: String] = [:]) async throws -> Data {
        let (route, query) = path.split(separator: "?", maxSplits: 1).map(String.init).splitQuery
        var url = server.appending(path: route)
        if let query, var parts = URLComponents(url: url, resolvingAgainstBaseURL: false) {
            parts.percentEncodedQuery = query
            url = parts.url ?? url
        }
        var request = URLRequest(url: url)
        request.httpMethod = method
        for (name, value) in headers { request.setValue(value, forHTTPHeaderField: name) }
        if let body {
            request.httpBody = body
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        request.timeoutInterval = timeout
        request.cachePolicy = .reloadIgnoringLocalCacheData
        request.setValue("Bearer \(try await accessToken())", forHTTPHeaderField: "Authorization")
        let (data, response) = try await session.data(for: request)
        try Self.check(response, data)
        return data
    }

    private static func check(_ response: URLResponse, _ data: Data) throws {
        guard let http = response as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        guard (200..<300).contains(http.statusCode) else {
            let body = String(decoding: data, as: UTF8.self).trimmingCharacters(in: .newlines)
            throw RelayStatusError(status: http.statusCode, body: body)
        }
    }
}
