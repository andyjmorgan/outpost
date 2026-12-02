import OutpostModel
import OutpostTransport
import SwiftUI

extension OutpostTone {
    init(_ tone: StatusTone) {
        self = switch tone {
        case .success: .success
        case .warning: .warning
        case .danger: .danger
        case .info: .info
        case .accent: .accent
        case .muted: .muted
        }
    }
}

/// The navigation list: the regular-width sidebar and the phone drawer.
struct NavigationContent: View {
    let app: AppModel
    @Bindable var navigation: AppNavigation
    let inDrawer: Bool
    @Environment(\.op) private var c
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var peeking: String?

    private var sessions: [ActivityRow] {
        Array(app.activity.rows.filter { $0.session.archivedAt == nil && $0.session.agent == nil }.prefix(10))
    }

    private var agents: [ActivityRow] {
        app.activity.rows.filter { $0.session.archivedAt == nil && $0.session.agent != nil }
            .sorted { $0.title.localizedStandardCompare($1.title) == .orderedAscending }
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                OPLogo()
                Spacer()
                if inDrawer {
                    Button { close() } label: { OPIcon.x.view(size: 14) }
                        .opStyle(.ghost, size: .icon)
                        .accessibilityLabel("Close navigation")
                        .help("Close navigation")
                }
            }
            .padding(.horizontal, 16)
            .frame(height: OPSize.bar)
            .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }

            ScrollView {
                VStack(alignment: .leading, spacing: 4) {
                    destinationRow(.activity, badge: app.badge(agents: false))
                    VStack(spacing: 1) { ForEach(sessions) { sessionRow($0) } }
                    destinationRow(.agents, badge: app.badge(agents: true))
                    VStack(spacing: 1) { ForEach(agents) { sessionRow($0) } }
                }
                .padding(16)
            }
            .onScrollPhaseChange { _, phase in if phase != .idle { peeking = nil } }
            .accessibilityLabel("Main")

            if let accounts = app.usage.accounts, !accounts.isEmpty {
                UsageNavItem(accounts: accounts) {
                    if inDrawer { close() }
                    navigation.usageOpen = true
                }
                    .help("Usage")
                    .padding(.horizontal, 12)
                    .padding(.vertical, 6)
                    .overlay(alignment: .top) { Rectangle().fill(c.border).frame(height: 1) }
            }

            VStack(spacing: 1) {
                destinationRow(.machines, badge: 0)
                destinationRow(.preferences, badge: 0)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
            .overlay(alignment: .top) { Rectangle().fill(c.border).frame(height: 1) }
        }
    }

    private func close() {
        withAnimation(reduceMotion ? .linear(duration: 0.01) : OPMotion.panelIn) { navigation.drawerOpen = false }
    }

    /// Exactly one row is lit: the session or agent on screen if it's listed, else its destination.
    private var litSession: String? {
        guard let open = navigation.openSession else { return nil }
        let listed = (sessions + agents).contains { $0.hostId == open.hostId && $0.session.id == open.sessionId }
        return listed ? "\(open.hostId)/\(open.sessionId)" : nil
    }

    private func destinationRow(_ destination: Destination, badge: Int) -> some View {
        let active = navigation.selection == destination && litSession == nil
        let iconColor: Color = switch destination {
        case .activity, .agents: c.accent
        case .machines: c.info
        case .preferences: active ? c.foreground : c.mutedForeground
        }
        return Button {
            navigation.selection = destination
            if inDrawer { close() }
        } label: {
            HStack(spacing: 12) {
                destination.icon.view(size: OPSize.icon).foregroundStyle(iconColor)
                Text(destination.title).opFont(.bodyMedium)
                Spacer(minLength: 0)
                if badge > 0 {
                    Text("\(badge)").opFont(.micro).monospacedDigit().foregroundStyle(c.warning)
                        .padding(.horizontal, 6).padding(.vertical, 1)
                        .background(c.warning.opacity(0.15), in: Capsule())
                        .accessibilityLabel("\(badge) need you")
                }
            }
            .foregroundStyle(active ? c.foreground : c.mutedForeground)
            .padding(.horizontal, 12)
            .frame(maxWidth: .infinity, minHeight: OPSize.hitTarget, alignment: .leading)
            .background(active ? c.elevated : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .accessibilityLabel(destination.title)
        .accessibilityAddTraits(active ? .isSelected : [])
    }

    private func sessionRow(_ row: ActivityRow) -> some View {
        SidebarSessionRow(app: app, row: row, active: litSession == row.id, peeking: $peeking) {
            navigation.open(hostId: row.hostId, session: row.session.id, agent: row.session.agent != nil)
        }
    }

    static func statusMark(_ session: Session, tone: StatusTone) -> (icon: OPIcon, tone: StatusTone)? {
        switch tone {
        case .danger: return (.circleAlert, tone)
        case .warning:
            let icon: OPIcon = switch session.pendingRequest?.kind {
            case "question", "elicitation": .messageCircleQuestion
            case "plan": .listChecks
            default: .shieldQuestion
            }
            return (icon, tone)
        default: return nil
        }
    }
}

private struct SidebarSessionRow: View {
    let app: AppModel
    let row: ActivityRow
    let active: Bool
    @Binding var peeking: String?
    let open: () -> Void
    @State private var pending: Task<Void, Never>?
    @State private var deleting = false
    @Environment(\.op) private var c

    var body: some View {
        let state = SessionDisplayState(row.session, stale: row.stale)
        let mark = NavigationContent.statusMark(row.session, tone: state.tone)
        Button {
            endPeek()
            open()
        } label: {
            HStack(spacing: 8) {
                OPSessionIcon(harness: Harness(row.session.harness.rawValue),
                              agent: row.session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl)) },
                              size: .sm, tinted: false, dim: row.session.status == "idle", working: state.live,
                              count: row.session.backgroundTasks.count)
                Text(row.title).opFont(.footnote).lineLimit(1)
                Spacer(minLength: 0)
                if let mark {
                    mark.icon.view(size: 14)
                        .foregroundStyle(mark.tone == .danger ? c.danger : c.warning)
                }
            }
            .foregroundStyle(active ? c.foreground : c.mutedForeground)
            .padding(.horizontal, 8)
            .frame(maxWidth: .infinity, minHeight: OPSize.hitTarget, alignment: .leading)
            .background(active ? c.elevated : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .onHover { inside in inside ? beginPeek() : endPeek() }
        .onDisappear { endPeek() }
        .anchorPreference(key: SessionPeekKey.self, value: .bounds) { peeking == row.id ? .init(row: row, bounds: $0) : nil }
        .sessionRowMenu(SessionRowCommands(app: app, row: row), deleting: $deleting) {
            endPeek()
            open()
        }
        .accessibilityLabel(row.title)
        .accessibilityValue("\(state.label), \(row.machine)")
        .accessibilityAddTraits(active ? .isSelected : [])
    }

    private func beginPeek() {
        pending?.cancel()
        pending = Task {
            try? await Task.sleep(for: .milliseconds(350))
            if !Task.isCancelled { peeking = row.id }
        }
    }

    private func endPeek() {
        pending?.cancel()
        pending = nil
        if peeking == row.id { peeking = nil }
    }
}
