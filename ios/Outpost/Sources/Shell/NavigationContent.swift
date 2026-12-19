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
    @AppStorage("outpost.sidebar.idleAgentsShown") private var idleAgentsShown = false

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

    private var openSessions: [ActivityRow] {
        app.activity.rows.filter { $0.session.archivedAt == nil && $0.session.agent == nil }
    }

    private var limit: Int? { inDrawer ? 10 : nil }

    /// While Activity is grouped by the person's groups, the sidebar is too: sessions in no group, then each group with something open.
    private var byGroups: Bool { app.groupsOn && app.preferences.activityByGroups && app.groups.loaded }

    private var sections: [ActivitySection] {
        let rows = openSessions
        guard byGroups else {
            return [ActivitySection(id: "ungrouped", label: "", rows: limit.map { Array(rows.prefix($0)) } ?? rows, bare: true)]
        }
        let folded = app.preferences.activityFolded
        return ActivitySections.sidebar(rows, groups: app.groups.groups, members: app.groups.members,
                                        folded: { ActivitySections.isFolded($0, folded: folded) }, limit: limit)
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
                heading(.agents, badge: app.badge(agents: true))
                    .padding(.top, 8)
                    .padding(.horizontal, 16)
                ViewThatFits(in: .vertical) {
                    agentSection(groups)
                    ScrollView { agentSection(groups) }.scrollIndicators(.automatic)
                }
                .frame(maxHeight: geometry.size.height / 2, alignment: .top)
                .fixedSize(horizontal: false, vertical: true)

                heading(.activity, badge: app.badge(agents: false))
                    .padding(.top, 8)
                    .padding(.horizontal, 16)
                ScrollView {
                    VStack(spacing: 1) {
                        ForEach(sections) { section in
                            if section.group == nil {
                                ForEach(section.rows) { sessionRow($0) }
                            } else {
                                groupSection(section)
                            }
                        }
                    }
                    .padding(.bottom, 8)
                    .padding(.horizontal, 16)
                }
                .onScrollPhaseChange { _, phase in if phase != .idle { peeking = nil } }
                .accessibilityLabel("Main")

                if !inDrawer {
                    SidebarTerminals(app: app, navigation: navigation)
                }
                foot
            }
        }
        .onChange(of: navigation.openSession?.sessionId, initial: true) {
            guard let open = navigation.openSession else { return }
            if groups.idle.contains(where: { $0.hostId == open.hostId && $0.session.id == open.sessionId }) {
                idleAgentsShown = true
            }
        }
    }

    /// A group's heading folds it here and on Activity, on every device.
    @ViewBuilder private func groupSection(_ section: ActivitySection) -> some View {
        let open = !ActivitySections.isFolded(section, folded: app.preferences.activityFolded)
        let waiting = ActivitySections.rollup(section.rows).waiting
        Button { toggleGroup(section, open: open) } label: {
            HStack(spacing: 6) {
                Text(section.label).opFont(.caption).lineLimit(1)
                Text("\(section.rows.count)").opFont(.monoSmall).foregroundStyle(c.faintForeground)
                Spacer(minLength: 0)
                if !open, waiting > 0 {
                    HStack(spacing: 4) {
                        Circle().fill(c.warning).frame(width: 6, height: 6)
                        Text("\(waiting)").opFont(.caption2).monospacedDigit()
                    }
                    .foregroundStyle(c.warning)
                }
                (open ? OPIcon.chevronUp : OPIcon.chevronDown).view(size: 10).foregroundStyle(c.faintForeground)
            }
            .foregroundStyle(c.mutedForeground)
            .padding(.horizontal, 8)
            .frame(maxWidth: .infinity, minHeight: 30, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .padding(.top, 6)
        .accessibilityLabel(section.label)
        .accessibilityValue([open ? "Expanded" : "Collapsed", waiting > 0 ? "\(waiting) waiting" : nil].compactMap { $0 }.joined(separator: ", "))
        if open { ForEach(section.rows) { sessionRow($0) } }
    }

    private func toggleGroup(_ section: ActivitySection, open: Bool) {
        let toasts = app.toasts, groups = app.groups
        Task {
            do { try await groups.setFolded(section.id, folded: open == section.foldedByDefault ? nil : open) } catch {
                toasts.show(OPToast(id: "group-fold", kind: .error, title: error.localizedDescription))
            }
        }
    }

    private func agentSection(_ groups: (favorites: [ActivityRow], active: [ActivityRow], idle: [ActivityRow])) -> some View {
        VStack(spacing: 1) {
            if !groups.favorites.isEmpty {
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
        .padding(.horizontal, 16)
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
            .frame(maxWidth: .infinity, minHeight: 28)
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

    private var usageValue: String {
        usageLevel == .danger ? "A limit is at 90% or more" : usageLevel == .warning ? "A limit is at 75% or more" : ""
    }

    /// One glass capsule: Usage, the agents' notes, and a settings menu for Triggers, Machines and Preferences.
    /// The phone adds a new session on the right.
    private var foot: some View {
        HStack {
            HStack(spacing: 0) {
                Button(action: openUsage) {
                    footIcon(.gauge) {
                        if usageLevel != .normal {
                            OPIcon.alertTriangle.view(size: 8)
                                .foregroundStyle(usageLevel == .danger ? c.danger : c.warning)
                                .offset(x: 6, y: -5)
                        }
                    }
                }
                .buttonStyle(.plain)
                .help("Usage")
                .accessibilityLabel("Usage")
                .accessibilityValue(usageValue)
                if app.inboxOn { inboxButton } else { notesMenu }
                settingsMenu
            }
            .padding(.horizontal, 4)
            .drawerGlass(Capsule())
            Spacer()
            if inDrawer, canStartSession {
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
        .padding(.horizontal, inDrawer ? 20 : 12)
        .padding(.top, 8)
        .padding(.bottom, inDrawer ? 24 : 12)
    }

    private func footIcon<B: View>(_ icon: OPIcon, active: Bool = false, @ViewBuilder badge: () -> B) -> some View {
        icon.view(size: OPSize.icon)
            .overlay(alignment: .topTrailing) { badge() }
            .foregroundStyle(active ? c.foreground : c.mutedForeground)
            .frame(width: OPSize.hitTarget, height: OPSize.hitTarget)
            .contentShape(Capsule())
    }

    private var inboxButton: some View {
        let (asked, unread) = Inbox.waiting(notes: app.activity.notes, questions: app.activity.questions)
        let active = navigation.selection == .inbox && litSession == nil && !terminalShown
        let parts = [asked > 0 ? "\(asked) \(asked == 1 ? "question" : "questions")" : nil, unread > 0 ? "\(unread) unread" : nil]
            .compactMap { $0 }.joined(separator: ", ")
        return Button { go(.inbox) } label: {
            footIcon(.symbol("tray"), active: active) {
                if asked + unread > 0 { InboxCount(count: asked + unread, question: asked > 0).offset(x: 8, y: -7) }
            }
        }
        .buttonStyle(.plain)
        .help("Inbox")
        .accessibilityLabel(parts.isEmpty ? "Inbox" : "Inbox, \(parts)")
    }

    private var notesMenu: some View {
        let notes = app.notes.notes
        return Menu {
            if notes.isEmpty {
                Text("No notes")
            } else {
                ForEach(notes) { note in
                    Button { openNote(note) } label: {
                        Label {
                            Text(note.title)
                            Text([note.body, note.machine, note.steer ? "Needs you" : nil].compactMap { $0 }.joined(separator: " · "))
                        } icon: {
                            Image(systemName: note.steer ? "exclamationmark.bubble" : "bubble.left")
                        }
                    }
                }
                Section {
                    Button("Clear", systemImage: "xmark.circle") { app.notes.clear() }
                }
            }
        } label: {
            footIcon(.symbol("bell")) {
                if !notes.isEmpty {
                    Text(notes.count > 9 ? "9+" : "\(notes.count)").opFont(.caption2).monospacedDigit()
                        .foregroundStyle(c.background)
                        .padding(.horizontal, 4).frame(minWidth: 15, minHeight: 15)
                        .background(c.foreground, in: Capsule())
                        .offset(x: 8, y: -7)
                }
            }
        }
        .menuOrder(.fixed)
        .help("Notes")
        .accessibilityLabel(notes.isEmpty ? "Notes" : "Notes, \(notes.count)")
    }

    private func openNote(_ note: AgentNotes.Note) {
        app.notes.dismiss(note.id)
        guard let sessionId = note.sessionId else { return }
        if inDrawer { close() }
        navigation.open(hostId: note.hostId, session: sessionId, agent: note.agent, requestId: note.requestId)
    }

    private var settingsMenu: some View {
        let active = [Destination.triggers, .machines, .preferences].contains(navigation.selection) && litSession == nil && !terminalShown
        return Menu {
            Button("Triggers", systemImage: "timer") { go(.triggers) }
            Button { go(.machines) } label: {
                Label {
                    Text("Machines")
                    if machineDown { Text("A machine is offline") }
                } icon: { Image(systemName: "server.rack") }
            }
            Button("Preferences", systemImage: "slider.horizontal.3") { go(.preferences) }
        } label: {
            footIcon(.settings, active: active) { if machineDown { downDot } }
        }
        .menuOrder(.fixed)
        .help("Settings")
        .accessibilityLabel("Settings")
        .accessibilityValue(machineDown ? "A machine is offline" : "")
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

    private func close() {
        withAnimation(reduceMotion ? .linear(duration: 0.01) : OPMotion.panelIn) { navigation.drawerOpen = false }
    }

    /// Exactly one row is lit: the session or agent on screen if it's listed, else its destination.
    private var litSession: String? {
        guard let open = navigation.openSession else { return nil }
        let listed = (openSessions + agentRows).contains { $0.hostId == open.hostId && $0.session.id == open.sessionId }
        return listed ? "\(open.hostId)/\(open.sessionId)" : nil
    }

    private var terminalShown: Bool {
        if case .terminal = navigation.path.last { return true }
        return false
    }

    private func heading(_ destination: Destination, badge: Int) -> some View {
        let active = navigation.selection == destination && litSession == nil && !terminalShown
        return HStack(spacing: 6) {
            Button { go(destination) } label: {
                HStack(spacing: 6) {
                    Text(destination.title).opFont(.overline)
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
            .accessibilityLabel(destination.title)
            .accessibilityAddTraits(.isHeader)
            if destination == .activity, !inDrawer {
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

    private func sessionRow(_ row: ActivityRow) -> some View {
        SidebarSessionRow(app: app, row: row, active: litSession == row.id, peeking: $peeking) {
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
    @Binding var peeking: String?
    let open: () -> Void
    @State private var pending: Task<Void, Never>?
    @State private var deleting = false
    @Environment(\.op) private var c

    var body: some View {
        let unread = app.unreadSpot(row)
        let state = SessionDisplayState(row.session, stale: row.stale, unread: unread)
        let mark = NavigationContent.statusMark(row.session, tone: state.tone)
        Button {
            endPeek()
            open()
        } label: {
            HStack(spacing: 8) {
                OPSessionIcon(harness: Harness(row.session.harness.rawValue),
                              agent: row.session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl), iconColor: $0.iconColor) },
                              size: .sm, tinted: false, dim: row.session.status == "idle" && !unread, working: state.live,
                              count: row.session.backgroundTasks.count)
                Text(row.title).opFont(unread ? .footnoteMedium : .footnote).lineLimit(1)
                    .foregroundStyle(unread ? c.foreground : active ? c.foreground : c.mutedForeground)
                Spacer(minLength: 0)
                if unread { UnreadSpot() }
                if let mark {
                    mark.icon.view(size: 14)
                        .foregroundStyle(mark.tone == .danger ? c.danger : c.warning)
                }
            }
            .foregroundStyle(active ? c.foreground : c.mutedForeground)
            .padding(.horizontal, 8)
            .frame(maxWidth: .infinity, minHeight: 30, alignment: .leading)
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
                    VStack(alignment: .leading, spacing: 1) {
                            Button { withAnimation(OPMotion.menuIn) { collapsed.toggle() } } label: {
                                HStack(spacing: 6) {
                                    Text("Terminals").opFont(.overline).foregroundStyle(c.faintForeground)
                                    Spacer(minLength: 0)
                                    (collapsed ? OPIcon.chevronUp : OPIcon.chevronDown).view(size: 10)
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
                        if !collapsed {
                            ForEach(rows) { row in self.row(hostId: row.hostId, machine: row.machine) }
                        }
                    }
                    .padding(.vertical, 8)
                    .padding(.horizontal, 16)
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
                OPIcon.squareTerminal.view(size: OPSize.icon).foregroundStyle(open ? c.foreground : c.mutedForeground)
                    .frame(width: 24, height: 24)
                Text(machine).opFont(.footnote).lineLimit(1)
                Spacer(minLength: 0)
            }
            .foregroundStyle(current ? c.foreground : c.mutedForeground)
            .padding(.horizontal, 8)
            .frame(maxWidth: .infinity, minHeight: OPSize.hitTarget, alignment: .leading)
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
