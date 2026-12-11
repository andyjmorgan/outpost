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
    /// The collapsed sidebar: icons only, 64 pt wide.
    var rail = false
    var toggle: (() -> Void)?
    @Environment(\.op) private var c
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var peeking: String?
    @AppStorage("outpost.sidebar.idleAgentsShown") private var idleAgentsShown = false
    @AppStorage("outpost.sidebar.usageCollapsed") private var usageCollapsed = false

    private var canStartSession: Bool { (app.activity.machines?.online ?? 0) > 0 }
    private var noMachines: Bool { app.activity.machines?.total == 0 }
    private static let addMachineHint = "Add a machine to start a session"

    /// The Activity plus: usable with a machine online, and still there, with a reason, when there are none.
    @ViewBuilder
    private func activityPlus<V: View>(_ button: V) -> some View {
        if canStartSession || noMachines {
            button
                .disabled(!canStartSession)
                .accessibilityLabel("New session")
                .accessibilityHint(noMachines ? Self.addMachineHint : "")
                .help(noMachines ? "" : "Activity")
                .overlay {
                    if noMachines {
                        Color.clear.contentShape(Rectangle())
                            .help(Self.addMachineHint)
                            .accessibilityHidden(true)
                    }
                }
        }
    }

    private var sessions: [ActivityRow] {
        let open = app.activity.rows.filter { $0.session.archivedAt == nil && $0.session.agent == nil }
        return inDrawer ? Array(open.prefix(10)) : open
    }

    private var agentRows: [ActivityRow] {
        app.activity.rows.filter { $0.session.archivedAt == nil && $0.session.agent != nil }
            .sorted { a, b in
                let aBusy = a.session.busyAgent, bBusy = b.session.busyAgent
                if aBusy != bBusy { return aBusy }
                return a.title.localizedStandardCompare(b.title) == .orderedAscending
            }
    }

    private var agentGroups: (favorites: [ActivityRow], active: [ActivityRow], idle: [ActivityRow]) {
        let all = agentRows
        let favorites = app.favorites.shortcuts(in: all)
        let promoted = Set(favorites.map(\.id))
        let rest = all.filter { !promoted.contains($0.id) }
        return (favorites, rest.filter { $0.session.busyAgent || $0.session.status == "failed" },
                rest.filter { !$0.session.busyAgent && $0.session.status != "failed" })
    }

    var body: some View {
        let groups = agentGroups
        GeometryReader { geometry in
            VStack(spacing: 0) {
                if !rail {
                    destinationRow(.agents, badge: app.badge(agents: true))
                        .padding(.top, 8)
                        .padding(.horizontal, 16)
                }
                ViewThatFits(in: .vertical) {
                    agentSection(groups)
                    ScrollView { agentSection(groups) }.scrollIndicators(.automatic)
                }
                .frame(maxHeight: geometry.size.height / 2, alignment: .top)
                .fixedSize(horizontal: false, vertical: true)

                destinationRow(.activity, badge: app.badge(agents: false))
                    .padding(.top, 8)
                    .padding(.horizontal, rail ? 8 : 16)
                    .frame(maxWidth: .infinity, alignment: rail ? .center : .leading)
                ScrollView {
                    VStack(spacing: 1) { ForEach(sessions) { sessionRow($0) } }
                        .padding(.bottom, 8)
                        .padding(.horizontal, rail ? 8 : 16)
                }
                .onScrollPhaseChange { _, phase in if phase != .idle { peeking = nil } }
                .accessibilityLabel("Main")

                if !inDrawer {
                    SidebarTerminals(app: app, navigation: navigation, rail: rail)
                }

                if inDrawer {
                    drawerUsage
                    drawerBar
                } else {
                    footer
                }
            }
        }
        .onChange(of: navigation.openSession?.sessionId, initial: true) {
            guard let open = navigation.openSession else { return }
            if groups.idle.contains(where: { $0.hostId == open.hostId && $0.session.id == open.sessionId }) {
                idleAgentsShown = true
            }
        }
    }

    private func agentSection(_ groups: (favorites: [ActivityRow], active: [ActivityRow], idle: [ActivityRow])) -> some View {
        VStack(spacing: 1) {
            if !groups.favorites.isEmpty {
                if rail {
                    VStack(spacing: 1) { ForEach(groups.favorites) { sessionRow($0) } }
                } else {
                    VStack(spacing: 4) {
                        ForEach(Array(stride(from: 0, to: groups.favorites.count, by: 3)), id: \.self) { start in
                            HStack(alignment: .top, spacing: 12) {
                                ForEach(groups.favorites[start..<min(start + 3, groups.favorites.count)]) { favoriteTile($0) }
                            }
                        }
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 4)
                }
            }
            ForEach(groups.active) { sessionRow($0) }
            if groups.idle.isEmpty {
                Rectangle().fill(c.border).frame(height: 1).padding(.vertical, 4)
            } else {
                idleDivider
                if idleAgentsShown {
                    ForEach(groups.idle) { sessionRow($0) }
                    Rectangle().fill(c.border).frame(height: 1).padding(.vertical, 4)
                }
            }
        }
        .padding(.top, rail ? 8 : 0)
        .padding(.horizontal, rail ? 8 : 16)
    }

    private func favoriteTile(_ row: ActivityRow) -> some View {
        FavoriteAgentTile(row: row, active: litSession == row.id) {
            navigation.open(hostId: row.hostId, session: row.session.id, agent: true, requestId: row.session.pendingRequest?.id)
        }
        .contextMenu {
            let commands = SessionRowCommands(app: app, row: row)
            if commands.canFavorite {
                Button("Remove favourite", systemImage: "star.fill", action: commands.toggleFavorite)
            }
        }
    }

    /// Only a chevron between two hairlines; the whole row is the button.
    private var idleDivider: some View {
        Button { withAnimation(OPMotion.menuIn) { idleAgentsShown.toggle() } } label: {
            HStack(spacing: 8) {
                Rectangle().fill(c.border).frame(height: 1)
                (idleAgentsShown ? OPIcon.chevronUp : OPIcon.chevronDown).view(size: 10)
                    .foregroundStyle(c.faintForeground)
                Rectangle().fill(c.border).frame(height: 1)
            }
            .frame(maxWidth: .infinity, minHeight: rail ? OPSize.hitTarget : 28)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .help(idleAgentsShown ? "Show active agents" : "Show all agents")
        .accessibilityLabel(idleAgentsShown ? "Show active agents" : "Show all agents")
        .accessibilityValue(idleAgentsShown ? "Expanded" : "Collapsed")
    }

    private func openUsage() {
        if inDrawer { close() }
        navigation.usageOpen = true
    }

    private var usageLevel: UsageText.Level {
        let used = (app.usage.accounts ?? []).flatMap(\.usage.limits).map { UsageText.level($0.usedPercent) }
        return used.contains(.danger) ? .danger : used.contains(.warning) ? .warning : .normal
    }

    /// The phone drawer's foot, as the system draws a toolbar: Machines and Preferences grouped on the left, a new session on the right.
    private var drawerBar: some View {
        HStack {
            HStack(spacing: 0) {
                ForEach([Destination.triggers, .machines, .preferences], id: \.self) { destination in
                    let active = navigation.selection == destination && litSession == nil && !terminalShown
                    Button { go(destination) } label: {
                        destination.icon.view(size: OPSize.icon)
                            .overlay(alignment: .topTrailing) { if destination == .machines, machineDown { downDot } }
                            .foregroundStyle(active ? c.foreground : c.mutedForeground)
                            .frame(width: OPSize.hitTarget, height: OPSize.hitTarget)
                            .contentShape(Capsule())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(destination.title)
                    .accessibilityValue(destination == .machines && machineDown ? "A machine is offline" : "")
                    .accessibilityAddTraits(active ? .isSelected : [])
                }
            }
            .padding(.horizontal, 4)
            .drawerGlass(Capsule())
            Spacer()
            if (app.activity.machines?.online ?? 0) > 0 {
                Button {
                    close()
                    navigation.newSession = NewSessionModel(app: app)
                } label: {
                    OPIcon.plus.view(size: OPSize.icon).foregroundStyle(c.foreground)
                        .frame(width: OPSize.hitTarget, height: OPSize.hitTarget)
                        .contentShape(Circle())
                }
                .buttonStyle(.plain)
                .drawerGlass(Circle())
                .accessibilityLabel("New session")
            }
        }
        .padding(.horizontal, 20)
        .padding(.top, 8)
        .padding(.bottom, 24)
    }

    @ViewBuilder private var drawerUsage: some View {
        if let accounts = app.usage.accounts, !accounts.isEmpty {
            VStack(alignment: .leading, spacing: 4) {
                sectionHeading("Usage", active: false, collapsed: $usageCollapsed, open: openUsage)
                if !usageCollapsed {
                    UsageNavItem(accounts: accounts, open: openUsage).padding(.horizontal, 4)
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
            .frame(maxWidth: .infinity)
            .overlay(alignment: .top) { Rectangle().fill(c.border).frame(height: 1) }
        }
    }

    @ViewBuilder private var usageWarning: some View {
        if usageLevel != .normal {
            OPIcon.alertTriangle.view(size: 8)
                .foregroundStyle(usageLevel == .danger ? c.danger : c.warning)
                .offset(x: 6, y: -5)
        }
    }

    private var usageValue: String {
        usageLevel == .danger ? "A limit is at 90% or more" : usageLevel == .warning ? "A limit is at 75% or more" : ""
    }

    /// One row of icons: Usage, Triggers, Machines, Preferences, then the collapse control. The rail keeps only Expand.
    private var footer: some View {
        HStack(spacing: 0) {
            if !rail {
                footerIcon(.gauge, label: "Usage", active: false, action: openUsage) { usageWarning }
                .accessibilityValue(usageValue)
                ForEach([Destination.triggers, .machines, .preferences], id: \.self) { destination in
                    footerIcon(destination.icon, label: destination.title,
                               active: navigation.selection == destination && litSession == nil && !terminalShown) { go(destination) } badge: {
                        if destination == .machines, machineDown { downDot }
                    }
                    .accessibilityValue(destination == .machines && machineDown ? "A machine is offline" : "")
                }
                Spacer(minLength: 0)
            }
            if toggle != nil {
                if !rail { Rectangle().fill(c.border).frame(width: 1, height: 16).padding(.horizontal, 4) }
                toggleButton
            }
        }
        .frame(maxWidth: .infinity, alignment: rail ? .center : .leading)
        .padding(.horizontal, 8)
        .padding(.top, 4)
        .padding(.bottom, 4)
        .overlay(alignment: .top) { Rectangle().fill(c.border).frame(height: 1) }
    }

    private func footerIcon<B: View>(_ icon: OPIcon, label: String, active: Bool, action: @escaping () -> Void,
                                     @ViewBuilder badge: () -> B) -> some View {
        Button(action: action) {
            icon.view(size: OPSize.icon)
                .overlay(alignment: .topTrailing) { badge() }
                .foregroundStyle(active ? c.foreground : c.mutedForeground)
                .frame(width: 28, height: 28)
                .background(active ? c.elevated : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
                .frame(width: OPSize.hitTarget, height: OPSize.hitTarget)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .help(label)
        .accessibilityLabel(label)
        .accessibilityAddTraits(active ? .isSelected : [])
    }

    private var machineDown: Bool {
        guard let m = app.activity.machines else { return false }
        return m.total > m.online || m.unreachable > 0
    }

    private var downDot: some View {
        Circle().fill(c.danger).frame(width: 6, height: 6).offset(x: 4, y: -3)
    }

    private func go(_ destination: Destination) {
        if navigation.selection == destination { navigation.path = [] } else { navigation.selection = destination }
        if inDrawer { close() }
    }

    @ViewBuilder private var toggleButton: some View {
        if let toggle {
            Button(action: toggle) { (rail ? OPIcon.panelLeftOpen : OPIcon.panelLeftClose).view(size: 14) }
                .opStyle(.ghost, size: .iconSmall)
                .foregroundStyle(c.mutedForeground)
                .accessibilityLabel(rail ? "Expand navigation" : "Collapse navigation")
                .help(rail ? "Expand" : "Collapse")
                .keyboardShortcut("s", modifiers: [.command, .control])
        }
    }

    private func close() {
        withAnimation(reduceMotion ? .linear(duration: 0.01) : OPMotion.panelIn) { navigation.drawerOpen = false }
    }

    /// Exactly one row is lit: the session or agent on screen if it's listed, else its destination.
    private var litSession: String? {
        guard let open = navigation.openSession else { return nil }
        let listed = (sessions + agentRows).contains { $0.hostId == open.hostId && $0.session.id == open.sessionId }
        return listed ? "\(open.hostId)/\(open.sessionId)" : nil
    }

    private var terminalShown: Bool {
        if case .terminal = navigation.path.last { return true }
        return false
    }

    /// Activity and Agents head their lists like Terminals does; only the rail keeps their icons.
    @ViewBuilder private func destinationRow(_ destination: Destination, badge: Int) -> some View {
        if !rail, destination == .activity || destination == .agents {
            heading(destination, badge: badge)
        } else {
            iconRow(destination, badge: badge)
        }
    }

    private func heading(_ destination: Destination, badge: Int) -> some View {
        let active = navigation.selection == destination && litSession == nil && !terminalShown
        return sectionHeading(destination.title, active: active, badge: badge,
                              collapsed: nil) { go(destination) }
    }

    private func sectionHeading(_ title: String, active: Bool, badge: Int = 0, collapsed: Binding<Bool>?,
                                open: @escaping () -> Void) -> some View {
        HStack(spacing: 6) {
            Button(action: open) {
                HStack(spacing: 6) {
                    Text(title).opFont(.overline)
                        .foregroundStyle(active ? c.foreground : c.faintForeground)
                    if badge > 0 {
                        Text("\(badge)").opFont(.caption2).monospacedDigit().foregroundStyle(c.warning)
                            .padding(.horizontal, 5)
                            .background(c.warning.opacity(0.15), in: Capsule())
                            .accessibilityLabel("\(badge) need you")
                    }
                    Spacer(minLength: 0)
                }
                .frame(maxWidth: .infinity, minHeight: 24, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .hoverEffect(.highlight)
            .accessibilityLabel(title)
            .accessibilityAddTraits(.isHeader)
            if let collapsed {
                Button { withAnimation(OPMotion.menuIn) { collapsed.wrappedValue.toggle() } } label: {
                    (collapsed.wrappedValue ? OPIcon.chevronRight : OPIcon.chevronDown).view(size: 10)
                        .foregroundStyle(c.faintForeground)
                        .frame(width: 20, height: 20)
                        .contentShape(Rectangle().inset(by: -8))
                }
                .buttonStyle(.plain)
                .accessibilityLabel(collapsed.wrappedValue ? "Show \(title)" : "Hide \(title)")
            }
            if title == Destination.activity.title, !inDrawer {
                activityPlus(Button { navigation.newSession = NewSessionModel(app: app) } label: {
                    OPIcon.plus.view(size: 10).foregroundStyle(c.mutedForeground)
                        .frame(width: 20, height: 20)
                        .overlay(RoundedRectangle(cornerRadius: OPRadius.sm).strokeBorder(c.border))
                        .contentShape(Rectangle().inset(by: -8))
                }
                .buttonStyle(.plain))
            }
        }
        .padding(.horizontal, 8)
        .padding(.bottom, 4)
    }

    private func iconRow(_ destination: Destination, badge: Int) -> some View {
        let active = navigation.selection == destination && litSession == nil && !terminalShown
        return Button { go(destination) } label: {
            HStack(spacing: 12) {
                destination.icon.view(size: OPSize.icon)
                    .overlay(alignment: .topTrailing) {
                        if rail, badge > 0 { Circle().fill(c.warning).frame(width: 6, height: 6).offset(x: 4, y: -3) }
                        if destination == .machines, machineDown { downDot }
                    }
                if !rail {
                    Text(destination.title).opFont(.bodyMedium)
                    Spacer(minLength: 0)
                }
                if !rail, badge > 0 {
                    Text("\(badge)").opFont(.caption2).monospacedDigit().foregroundStyle(c.warning)
                        .padding(.horizontal, 6).padding(.vertical, 1)
                        .background(c.warning.opacity(0.15), in: Capsule())
                        .accessibilityLabel("\(badge) need you")
                }
            }
            .foregroundStyle(active ? c.foreground : c.mutedForeground)
            .padding(.horizontal, rail ? 0 : 12)
            .frame(maxWidth: .infinity, minHeight: rail ? OPSize.hitTarget : 36, alignment: rail ? .center : .leading)
            .background(active ? c.elevated : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .help(rail ? destination.title : "")
        .accessibilityLabel(destination.title)
        .accessibilityValue(destination == .machines && machineDown ? "A machine is offline" : "")
        .overlay(alignment: .trailing) {
            if !rail, destination == .activity, !inDrawer {
                activityPlus(Button { navigation.newSession = NewSessionModel(app: app) } label: { OPIcon.plus.view(size: 12) }
                    .opStyle(.outline, size: .iconSmall)
                    .foregroundStyle(c.mutedForeground)
                    .padding(.trailing, 8))
            }
        }
        .accessibilityAddTraits(active ? .isSelected : [])
    }

    private func sessionRow(_ row: ActivityRow) -> some View {
        SidebarSessionRow(app: app, row: row, active: litSession == row.id, rail: rail, peeking: $peeking) {
            navigation.open(hostId: row.hostId, session: row.session.id, agent: row.session.agent != nil, requestId: row.session.pendingRequest?.id)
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

private struct FavoriteAgentTile: View {
    let row: ActivityRow
    let active: Bool
    let open: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        let state = SessionDisplayState(row.session, stale: row.stale)
        let mark = NavigationContent.statusMark(row.session, tone: state.tone)
        Button(action: open) {
            VStack(spacing: 4) {
                OPSessionIcon(harness: Harness(row.session.harness.rawValue),
                              agent: row.session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl), iconColor: $0.iconColor) },
                              size: .lg, tinted: false, dim: row.session.status == "idle", working: state.live,
                              count: row.session.backgroundTasks.count)
                    .overlay(alignment: .topTrailing) {
                        if let mark {
                            Circle().fill(mark.tone == .danger ? c.danger : c.warning).frame(width: 8, height: 8).offset(x: 2, y: -2)
                        }
                    }
                Text(row.title).opFont(.caption).foregroundStyle(active ? c.foreground : c.mutedForeground).lineLimit(1)
            }
            .frame(width: 72)
            .padding(.vertical, 4)
            .background(active ? c.elevated : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .accessibilityLabel(row.title)
        .accessibilityValue("\(state.label), \(row.machine)")
        .accessibilityAddTraits(active ? .isSelected : [])
        .accessibilityHint("Opens chat")
    }
}

private struct SidebarSessionRow: View {
    let app: AppModel
    let row: ActivityRow
    let active: Bool
    var rail = false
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
                              agent: row.session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl), iconColor: $0.iconColor) },
                              size: .sm, tinted: false, dim: row.session.status == "idle", working: state.live,
                              count: row.session.backgroundTasks.count)
                    .overlay(alignment: .topTrailing) {
                        if rail, let mark {
                            Circle().fill(mark.tone == .danger ? c.danger : c.warning).frame(width: 6, height: 6).offset(x: 2, y: -2)
                        }
                    }
                if !rail {
                    Text(row.title).opFont(.footnote).lineLimit(1)
                    Spacer(minLength: 0)
                }
                if !rail, let mark {
                    mark.icon.view(size: 14)
                        .foregroundStyle(mark.tone == .danger ? c.danger : c.warning)
                }
            }
            .foregroundStyle(active ? c.foreground : c.mutedForeground)
            .padding(.horizontal, rail ? 0 : 8)
            .frame(maxWidth: .infinity, minHeight: rail ? OPSize.hitTarget : 30, alignment: rail ? .center : .leading)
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

/// One row per machine with open shells or tmux sessions; a row opens that machine's terminal.
private struct SidebarTerminals: View {
    let app: AppModel
    let navigation: AppNavigation
    let rail: Bool
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.op) private var c
    @AppStorage("outpost.sidebar.terminalsCollapsed") private var collapsed = false

    private var store: TerminalStore { app.terminals }
    private var hosts: [ActivityHost] { app.activity.hosts.filter(\.terminal) }

    var body: some View {
        let rows = store.listed
        // An empty view never starts its task, so a zero-height placeholder keeps the tmux poll running.
        VStack(spacing: 0) {
            Color.clear.frame(height: 0)
            if !rows.isEmpty {
                ScrollView {
                    VStack(alignment: rail ? .center : .leading, spacing: 1) {
                        if rail {
                            Rectangle().fill(c.border).frame(width: 31, height: 1).padding(.bottom, 8)
                        } else {
                            Button { withAnimation(OPMotion.menuIn) { collapsed.toggle() } } label: {
                                HStack(spacing: 6) {
                                    Text("Terminals").opFont(.overline).foregroundStyle(c.faintForeground)
                                    Spacer(minLength: 0)
                                    (collapsed ? OPIcon.chevronDown : OPIcon.chevronUp).view(size: 10)
                                        .foregroundStyle(c.faintForeground)
                                        .frame(width: 20, height: 20)
                                }
                                .frame(minHeight: 24)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .padding(.horizontal, 8).padding(.bottom, 4)
                            .accessibilityLabel("Terminals")
                            .accessibilityValue(collapsed ? "Hidden" : "Shown")
                            .accessibilityAddTraits(.isHeader)
                        }
                        if !collapsed {
                            ForEach(rows) { row in self.row(hostId: row.hostId, machine: row.machine) }
                        } else if rail {
                            Button { withAnimation(OPMotion.menuIn) { collapsed = false } } label: {
                                OPIcon.squareTerminal.view(size: OPSize.icon).foregroundStyle(c.mutedForeground)
                                    .frame(maxWidth: .infinity, minHeight: OPSize.hitTarget)
                                    .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .hoverEffect(.highlight)
                            .help("Terminals")
                            .accessibilityLabel("Show terminals")
                        }
                    }
                    .padding(.vertical, 8)
                    .padding(.horizontal, rail ? 8 : 16)
                }
                .scrollBounceBehavior(.basedOnSize)
                .frame(maxHeight: min(CGFloat(rows.count) * 45 + 40, 220))
                .fixedSize(horizontal: false, vertical: true)
                .overlay(alignment: .top) { Rectangle().fill(c.border).frame(height: 1) }
                .accessibilityElement(children: .contain)
                .accessibilityLabel("Terminals")
            }
        }
        .task(id: hosts.map(\.hostId)) {
            while !Task.isCancelled {
                if scenePhase == .active { await store.loadTmux(hosts: hosts) }
                try? await Task.sleep(for: .seconds(10))
            }
        }
    }

    private func row(hostId: String, machine: String) -> some View {
        let open = store.container(hostId) != nil
        let current = navigation.path.last == .terminal(hostId: hostId)
        return Button {
            if !open, let first = store.tmux.first(where: { $0.hostId == hostId }) {
                store.openTmux(hostId: hostId, machine: machine, name: first.name)
            }
            guard store.container(hostId) != nil, !current else { return }
            navigation.path.append(.terminal(hostId: hostId))
        } label: {
            HStack(spacing: 8) {
                OPIcon.squareTerminal.view(size: OPSize.icon).foregroundStyle(open ? c.accent : c.mutedForeground)
                    .frame(width: 24, height: 24)
                if !rail {
                    Text(machine).opFont(.footnote).lineLimit(1)
                    Spacer(minLength: 0)
                }
            }
            .foregroundStyle(current ? c.foreground : c.mutedForeground)
            .padding(.horizontal, rail ? 0 : 8)
            .frame(maxWidth: .infinity, minHeight: OPSize.hitTarget, alignment: rail ? .center : .leading)
            .background(current ? c.elevated : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .help(machine)
        .accessibilityLabel(machine)
        .accessibilityAddTraits(current ? .isSelected : [])
    }
}

private extension View {
    @ViewBuilder func drawerGlass<S: Shape>(_ shape: S) -> some View {
        if #available(iOS 26, *) {
            glassEffect(.regular.interactive(), in: shape)
        } else {
            background(.regularMaterial, in: shape)
        }
    }
}
