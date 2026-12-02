import Foundation
import OutpostTransport

/// The words the Machines screens derive from a relay host and host.info.
public enum MachineText {
    /// `macOS · arm64`; `—` without an OS. A missing arch is left out rather than printed as `undefined`.
    public static func system(os: String?, arch: String?) -> String {
        guard let os, !os.isEmpty else { return "—" }
        let name = switch os {
        case "linux": "Linux"
        case "darwin": "macOS"
        case "windows": "Windows"
        default: os
        }
        guard let arch, !arch.isEmpty else { return name }
        return "\(name) · \(arch)"
    }

    /// `Linux · amd64 · agent v0.1.412`, or `—`.
    public static func subtitle(_ host: RelayHost) -> String {
        let system = system(os: host.os, arch: host.arch)
        let agent = host.agentVersion.flatMap { $0.isEmpty ? nil : "agent \($0)" }
        return [system, agent].compactMap { $0 }.joined(separator: " · ")
    }

    /// `1 of 2 online`, `No machines`.
    public static func summary(online: Int, total: Int) -> String {
        total == 0 ? "No machines" : "\(online) of \(total) online"
    }

    /// Online first, then by name.
    public static func sorted<T>(_ items: [T], online: (T) -> Bool, name: (T) -> String) -> [T] {
        items.sorted { a, b in
            if online(a) != online(b) { return online(a) }
            return name(a).localizedCompare(name(b)) == .orderedAscending
        }
    }

    /// A harness's raw `--version`: drops a trailing `(…)` and a leading `codex-cli `.
    public static func cleanVersion(_ raw: String) -> String {
        var v = raw.trimmingCharacters(in: .whitespaces)
        if let r = v.range(of: #"\s*\([^)]*\)$"#, options: .regularExpression) { v.removeSubrange(r) }
        if v.hasPrefix("codex-cli ") { v.removeFirst("codex-cli ".count) }
        return v
    }

    public static func sessions(_ n: Int) -> String { n == 1 ? "1 session" : "\(n) sessions" }

    public static func volumes(_ n: Int) -> String { n == 1 ? "1 volume" : "\(n) volumes" }

    public static func cores(_ n: Int) -> String { n == 1 ? "1 core" : "\(n) cores" }

    /// The command the Add sheet shows, for the server this app is signed in to.
    public static func installCommand(server: URL) -> String {
        var base = server.absoluteString
        while base.hasSuffix("/") { base.removeLast() }
        return "curl -fsSL \(base)/install.sh | sh"
    }

    /// Ids seen now that were not in the previous successful list; none on the first.
    public static func added(previous: Set<String>?, now: [RelayHost]) -> [RelayHost] {
        guard let previous else { return [] }
        return now.filter { !previous.contains($0.hostId) }
    }
}

/// Names given to machines on this device. The server has no rename, so the name stays here.
public final class MachineNames: @unchecked Sendable {
    private let defaults: UserDefaults
    private let key: String
    private let lock = NSLock()

    public init(defaults: UserDefaults = .standard, key: String = "outpost.machineNames") {
        self.defaults = defaults
        self.key = key
    }

    public var all: [String: String] {
        lock.withLock { (defaults.dictionary(forKey: key) as? [String: String]) ?? [:] }
    }

    public func name(_ hostId: String) -> String? { all[hostId] }

    /// An empty name clears the local one.
    public func set(_ name: String?, for hostId: String) {
        let trimmed = name?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        lock.withLock {
            var names = (defaults.dictionary(forKey: key) as? [String: String]) ?? [:]
            names[hostId] = trimmed.isEmpty ? nil : String(trimmed.prefix(64))
            defaults.set(names, forKey: key)
        }
    }
}
