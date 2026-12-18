import Foundation
import OutpostTransport

/// What a status means. The app maps each to a colour; it is always shown with a label or glyph.
public enum StatusTone: String, Sendable {
    case success, warning, danger, info, accent, muted
}

/// The label, tone and liveness a session row shows: sessionState() in web/src/session/SessionRow.tsx.
public struct SessionDisplayState: Equatable, Sendable {
    public var label: String
    public var tone: StatusTone
    public var live: Bool

    /// `unread` shows an idle worker with output not yet seen as Unread.
    public init(_ session: Session, stale: Bool = false, unread: Bool = false) {
        if session.archivedAt != nil {
            self = .init(label: "Complete", tone: .muted, live: false)
        } else if let prep = session.preparation {
            let tone: StatusTone = stale ? .muted : prep.phase == "failed" ? .danger : prep.phase == "cancelled" ? .muted : .info
            self = .init(label: Self.setupLabel(prep), tone: tone, live: !stale && session.status == "starting")
        } else {
            switch session.status {
            case "waiting":
                let label = switch session.pendingRequest?.kind {
                case "question", "elicitation": "Question"
                case "plan": "Plan to review"
                default: "Approval"
                }
                self = .init(label: label, tone: .warning, live: false)
            case "running": self = .init(label: "Working", tone: .accent, live: !stale)
            case "starting": self = .init(label: "Starting", tone: .info, live: !stale)
            case "failed":
                self = .init(label: session.lastError?.class == "usage_limit" ? "Usage limit" : "Failed", tone: .danger, live: false)
            case "idle": self = unread ? .init(label: "Unread", tone: .info, live: false) : .init(label: "Idle", tone: .muted, live: false)
            default: self = .init(label: session.status.rawValue, tone: .muted, live: false)
            }
        }
    }

    init(label: String, tone: StatusTone, live: Bool) {
        self.label = label
        self.tone = tone
        self.live = live
    }

    /// The worktree-setup label, with a percentage while there's a total to measure against.
    static func setupLabel(_ prep: SessionPreparation) -> String {
        let base: String = switch prep.phase {
        case "preparing": "Preparing worktree"
        case "clone": "Cloning"
        case "fetch": "Fetching"
        case "import": "Importing objects"
        case "checkout": "Checking out files"
        case "finalizing": "Starting session"
        case "cancelling": "Cancelling setup"
        case "cancelled": "Draft"
        case "failed": "Setup failed"
        default: prep.phase.rawValue
        }
        guard let total = prep.total, total != 0, !["failed", "cancelled", "cancelling"].contains(prep.phase) else { return base }
        return "\(base) \(100 * (prep.done ?? 0) / total)%"
    }
}

extension Session {
    /// Waiting on the person: the strip, the toast and the badges count these.
    public var needsYou: Bool { status == "waiting" && archivedAt == nil }

    /// Working, waiting or running background work: a named agent the sidebar keeps above the disclosure.
    public var busyAgent: Bool {
        status == "running" || status == "starting" || needsYou || pendingRequest != nil || !backgroundTasks.isEmpty
    }
}
