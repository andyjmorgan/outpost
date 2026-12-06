import Foundation

/// How far the MCP key reaches. Steering includes starting sessions in full access.
public struct MCPLevel: Codable, Equatable, Sendable {
    public var enabled: Bool
    public var steer: Bool

    public init(enabled: Bool, steer: Bool) {
        self.enabled = enabled
        self.steer = enabled && steer
    }

    public init(_ setting: McpSetting) { self.init(enabled: setting.enabled, steer: setting.steer) }
    public init(_ state: McpState) { self.init(enabled: state.enabled, steer: state.steer) }

    /// Off, then reading, then steering: each holds everything the one before it does.
    public var rank: Int { !enabled ? 0 : steer ? 2 : 1 }
}

/// The relay holds the account's MCP setting but is not trusted to say what a machine grants: what it says is
/// only ever enough to take access away. Giving a machine more takes a person having chosen it on this device.
public enum MCPPolicy {
    public enum Decision: Equatable, Sendable { case apply, skip, confirm }

    public static func decide(want: MCPLevel, has: MCPLevel, confirmed: MCPLevel?) -> Decision {
        if want.rank < has.rank { return .apply }
        if want.rank == has.rank { return .skip }
        return want.rank <= (confirmed?.rank ?? 0) ? .apply : .confirm
    }

    /// What goes out in mcp.set. A narrowing carries at least the machine's own revision, so a stale revision
    /// from the relay cannot make the machine ignore it.
    public static func message(_ want: MCPLevel, revision: Int, has: McpState?) -> McpSetting {
        var revision = revision
        if let has, want.rank < MCPLevel(has).rank { revision = max(revision, has.revision) }
        return McpSetting(enabled: want.enabled, steer: want.steer, fullAccess: want.steer, revision: revision)
    }

    /// Whether to send the setting to a machine nobody asked about just now. The same level again is sent when it is
    /// within what was confirmed here, so a machine fetches a rotated key.
    public static func unasked(want: MCPLevel, has: McpState, confirmed: MCPLevel?) -> Bool {
        switch decide(want: want, has: MCPLevel(has), confirmed: confirmed) {
        case .apply: true
        case .skip: want.rank <= (confirmed?.rank ?? 0)
        case .confirm: false
        }
    }

    /// A newer off for a machine that says off too. One still turning MCP on for another device says off until it
    /// has, so this goes out and is ordered after that.
    public static func offAgain(want: MCPLevel, revision: Int, has: McpState) -> Bool {
        !want.enabled && !has.enabled && has.revision < revision
    }

    /// On a machine that has just trusted this device: only what needs nobody's say.
    public static func onTrust(want: MCPLevel, has: McpState, confirmed: MCPLevel?) -> Bool {
        decide(want: want, has: MCPLevel(has), confirmed: confirmed) == .apply
    }
}

/// The level a person last chose on this device, per account. Nothing the relay returns can set it.
public enum MCPConfirmed {
    static func key(_ account: String) -> String { "outpost.mcpConfirmed." + account }

    public static func read(account: String?, defaults: UserDefaults = .standard) -> MCPLevel? {
        guard let account, let data = defaults.data(forKey: key(account)) else { return nil }
        return try? JSONDecoder().decode(MCPLevel.self, from: data)
    }

    public static func write(_ level: MCPLevel, account: String?, defaults: UserDefaults = .standard) {
        guard let account, let data = try? JSONEncoder().encode(MCPLevel(enabled: level.enabled, steer: level.steer)) else { return }
        defaults.set(data, forKey: key(account))
    }
}
