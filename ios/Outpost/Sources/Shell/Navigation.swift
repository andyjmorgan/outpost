import Foundation
import Observation

enum Destination: String, Codable, CaseIterable, Hashable {
    case activity, agents, machines, preferences

    var title: String {
        switch self {
        case .activity: "Activity"
        case .agents: "Agents"
        case .machines: "Machines"
        case .preferences: "Preferences"
        }
    }

    var icon: OPIcon {
        switch self {
        case .activity: .activity
        case .agents: .bot
        case .machines: .server
        case .preferences: .slidersHorizontal
        }
    }
}

enum Route: Hashable, Codable {
    case session(hostId: String, sessionId: String)
    case agentChat(hostId: String, sessionId: String)
    case machine(hostId: String)
    case terminal(hostId: String)
    case canvasGallery
    case machinesGallery
}

/// One model for both layouts, so a width change swaps containers without losing place.
@MainActor @Observable
final class AppNavigation {
    var selection: Destination = .activity
    var paths: [Destination: [Route]] = [:]
    var drawerOpen = false
    var usageOpen = false

    var path: [Route] {
        get { paths[selection] ?? [] }
        set { paths[selection] = newValue }
    }

    /// The session on screen, if any: the strip never shows it.
    var openSession: (hostId: String, sessionId: String)? {
        switch path.last {
        case .session(let h, let s), .agentChat(let h, let s): (h, s)
        default: nil
        }
    }

    func show(_ destination: Destination) {
        selection = destination
        drawerOpen = false
    }

    /// A session opens in Activity's stack; a named agent's chat in Agents'.
    func open(hostId: String, session: String, agent: Bool) {
        if agent {
            selection = .agents
            paths[.agents] = [.agentChat(hostId: hostId, sessionId: session)]
        } else {
            selection = .activity
            paths[.activity] = [.session(hostId: hostId, sessionId: session)]
        }
        drawerOpen = false
    }

    // MARK: Restoration

    struct Saved: Codable {
        var selection: Destination
        var paths: [Destination: [Route]]
    }

    var saved: Data {
        get { (try? JSONEncoder().encode(Saved(selection: selection, paths: paths))) ?? Data() }
        set {
            guard let s = try? JSONDecoder().decode(Saved.self, from: newValue) else { return }
            selection = s.selection
            paths = s.paths.mapValues { Array($0.prefix { $0 != .canvasGallery && $0 != .machinesGallery }) }
        }
    }
}
