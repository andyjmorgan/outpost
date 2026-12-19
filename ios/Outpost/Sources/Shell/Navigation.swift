import Foundation
import Observation

enum Destination: String, Codable, CaseIterable, Hashable {
    case activity, agents, triggers, machines, preferences, inbox

    var title: String {
        switch self {
        case .activity: "Activity"
        case .agents: "Agents"
        case .triggers: "Triggers"
        case .machines: "Machines"
        case .preferences: "Preferences"
        case .inbox: "Inbox"
        }
    }

    var icon: OPIcon {
        switch self {
        case .activity: .activity
        case .agents: .bot
        case .triggers: .symbol("timer")
        case .machines: .server
        case .preferences: .slidersHorizontal
        case .inbox: .symbol("tray")
        }
    }
}

enum Route: Hashable, Codable {
    case session(hostId: String, sessionId: String)
    case agentChat(hostId: String, sessionId: String)
    case request(hostId: String, sessionId: String, requestId: String)
    case machine(hostId: String)
    case terminal(hostId: String)
    case inboxNote(hostId: String, noteId: String)
    case inboxQuestion(hostId: String, questionId: String)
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
    var newSession: NewSessionModel?
    var refreshes = 0
    private(set) var lastSession: String?
    private var ahead: [Destination: [Route]] = [:]

    /// A one-step pop keeps what it left for Forward; any other change forgets it, as a browser does.
    var path: [Route] {
        get { paths[selection] ?? [] }
        set {
            let old = path
            if newValue == old.dropLast(), let last = old.last {
                ahead[selection, default: []].append(last)
            } else if newValue.count == old.count + 1, newValue.dropLast() == old[...],
                      let next = newValue.last, next == ahead[selection]?.last {
                ahead[selection]?.removeLast()
            } else if newValue != old {
                ahead[selection] = []
            }
            paths[selection] = newValue
            switch newValue.last {
            case .session(let h, let s), .agentChat(let h, let s), .request(let h, let s, _): lastSession = "\(h)/\(s)"
            default: break
            }
        }
    }

    var canGoBack: Bool { !path.isEmpty }
    var canGoForward: Bool { !(ahead[selection] ?? []).isEmpty }

    func back() { if canGoBack { path.removeLast() } }

    func forward() {
        if let next = ahead[selection]?.last { path.append(next) }
    }

    /// The session on screen, if any: the strip never shows it.
    var openSession: (hostId: String, sessionId: String)? {
        switch path.last {
        case .session(let h, let s), .agentChat(let h, let s), .request(let h, let s, _): (h, s)
        default: nil
        }
    }

    func show(_ destination: Destination) {
        selection = destination
        drawerOpen = false
    }

    /// A session opens in Activity's stack; a named agent's chat in Agents'.
    func open(hostId: String, session: String, agent: Bool, requestId: String? = nil) {
        selection = agent ? .agents : .activity
        if let requestId {
            path = [.request(hostId: hostId, sessionId: session, requestId: requestId)]
        } else {
            path = [agent ? .agentChat(hostId: hostId, sessionId: session) : .session(hostId: hostId, sessionId: session)]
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
