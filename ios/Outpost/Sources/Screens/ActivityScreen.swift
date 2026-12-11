import OutpostModel
import OutpostTransport
import SwiftUI

struct ActivityScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c
    @State private var foldedRaw = "complete"
    @State private var highlighted: String?
    @State private var listWidth: CGFloat = 0
    @State private var filter = ActivityFilter()
    @State private var filtering = false
    @FocusState private var listFocused: Bool

    enum Group: String, CaseIterable {
        case active, idle, complete

        var title: String {
            switch self {
            case .active: "Active"
            case .idle: "Idle"
            case .complete: "Complete"
            }
        }

        static func of(_ session: Session) -> Group {
            if session.archivedAt != nil { return .complete }
            return ["running", "starting", "waiting"].contains(session.status) ? .active : .idle
        }
    }

    private var folded: Set<String> {
        get { Set(foldedRaw.split(separator: ",").map(String.init)) }
    }

    private func toggle(_ group: Group) {
        var set = folded
        if set.contains(group.rawValue) { set.remove(group.rawValue) } else { set.insert(group.rawValue) }
        foldedRaw = set.sorted().joined(separator: ",")
    }

    private var online: Int { app.activity.machines?.online ?? 0 }
    private var noMachines: Bool { app.activity.machines?.total == 0 }
    private static let addMachineHint = "Add a machine to start a session"

    /// Disabled controls drop the pointer, so the reason is also a hover target sitting on top.
    private func hintedNewSession<V: View>(_ control: V, readyHelp: String = "") -> some View {
        control
            .accessibilityHint(noMachines ? Self.addMachineHint : "")
            .help(noMachines ? "" : readyHelp)
            .overlay {
                if noMachines {
                    Color.clear.contentShape(Rectangle())
                        .help(Self.addMachineHint)
                        .accessibilityHidden(true)
                }
            }
    }

    var body: some View {
        ScrollViewReader { proxy in
            page.onChange(of: highlighted) { _, id in
                if listFocused, let id { withAnimation(.snappy(duration: 0.2)) { proxy.scrollTo(id) } }
            }
        }
        .onChange(of: navigation.lastSession, initial: true) { _, id in highlighted = id }
        .onAppear { if HardwareKeyboard.shared.connected { listFocused = true } }
    }

    private var page: some View {
        PageScroll {
            if regular {
                OPPageHeader(title: "Activity") {
                    HStack(spacing: 8) {
                        Button { filtering = true } label: {
                            Label(filter.isEmpty ? "Filter" : "Filter · \(filter.count)", systemImage: "line.3.horizontal.decrease")
                        }
                        .opStyle(filter.isEmpty ? .outline : .accentOutline, size: .small)
                        .disabled(!app.activity.loaded)
                        hintedNewSession(
                            Button { navigation.newSession = NewSessionModel(app: app) } label: { Label("New", systemImage: "plus") }
                                .opStyle(.accentOutline, size: .small).disabled(online == 0)
                                .accessibilityLabel("New session")
                        )
                    }
                }
            }
            if let m = app.activity.machines, m.total > 0, m.online == 0 {
                OPCallout(tone: .warning) {
                    HStack {
                        Text("Your machines are offline.")
                        Spacer(minLength: 8)
                        Button("See machines") { navigation.show(.machines) }.opStyle(.outline, size: .small)
                    }
                }
            }
            if !app.activity.loaded {
                Text("Loading…").opFont(.footnote).foregroundStyle(c.mutedForeground)
            } else if app.activity.machines?.total == 0 {
                OPListCard {
                    OPListEmpty(icon: .server, title: "Add a machine to get started") {
                        Button("Add") { navigation.show(.machines) }.opStyle(.accentOutline, size: .small)
                    }
                }
            } else if sessions.isEmpty, !filter.isEmpty {
                OPListCard {
                    OPListEmpty(icon: .activity, title: "No sessions match") {
                        Button("Clear filters") { filter = ActivityFilter() }.opStyle(.outline, size: .small)
                    }
                }
            } else if sessions.isEmpty {
                OPListCard {
                    OPListEmpty(icon: .activity, title: "No sessions yet") { EmptyView() }
                }
            } else {
                TimelineView(.periodic(from: .now, by: freshest)) { context in
                    VStack(alignment: .leading, spacing: regular ? 24 : 16) {
                        ForEach(Group.allCases, id: \.self) { group in
                            let rows = rows(in: group)
                            if !rows.isEmpty { section(group, rows, now: context.date) }
                        }
                    }
                }
                .focusable()
                .focused($listFocused)
                .focusEffectDisabled()
                .onKeyPress(.upArrow) { move(-1) }
                .onKeyPress(.downArrow) { move(1) }
                .onKeyPress(.return) { openHighlighted() }
                .onKeyPress(.space) { openHighlighted() }
            }
        }
        .refreshable { await app.activity.load() }
        .sheet(isPresented: $filtering) {
            ActivityFilterSheet(rows: app.activity.rows, hosts: app.activity.hosts, applied: filter,
                                isFlagged: app.marks.flagged) { filter = $0 }
        }
        .toolbar {
            if !regular {
                ToolbarItem(placement: .primaryAction) { filterButton }
                ToolbarItem(placement: .primaryAction) {
                    hintedNewSession(
                        Button { navigation.newSession = NewSessionModel(app: app) } label: { OPIcon.plus.view(size: 14) }
                            .disabled(online == 0)
                            .accessibilityLabel("New session"),
                        readyHelp: "Activity"
                    )
                }
            }
        }
    }

    /// Seconds tick while a row is under a minute old; minutes are enough after that.
    private var freshest: TimeInterval {
        let now = Date()
        let fresh = sessions.contains { row in
            guard let at = Timestamp.parse(row.session.preparation?.reportedAt ?? row.session.updatedAt) else { return false }
            return now.timeIntervalSince(at) < 60
        }
        return fresh ? 1 : 30
    }

    private var visibleRows: [ActivityRow] {
        Group.allCases.filter { !folded.contains($0.rawValue) }
            .flatMap { rows(in: $0) }
    }

    private func move(_ step: Int) -> KeyPress.Result {
        let rows = visibleRows
        guard !rows.isEmpty else { return .ignored }
        let index = rows.firstIndex { $0.id == highlighted }.map { $0 + step } ?? (step > 0 ? 0 : rows.count - 1)
        highlighted = rows[min(max(index, 0), rows.count - 1)].id
        return .handled
    }

    private func openHighlighted() -> KeyPress.Result {
        guard let row = visibleRows.first(where: { $0.id == highlighted }) else { return .ignored }
        navigation.open(hostId: row.hostId, session: row.session.id, agent: false, requestId: row.session.pendingRequest?.id)
        return .handled
    }

    /// Named agents have their own page; Activity is for plain sessions only.
    private var sessions: [ActivityRow] { filter.apply(app.activity.rows, isFlagged: app.marks.flagged) }

    private func rows(in group: Group) -> [ActivityRow] {
        app.marks.ranked(sessions.filter { Group.of($0.session) == group })
    }

    private var filterButton: some View {
        Button { filtering = true } label: {
            Image(systemName: "line.3.horizontal.decrease")
                .font(.system(size: 15, weight: .medium))
                .foregroundStyle(filter.isEmpty ? c.foreground : c.accent)
                .overlay(alignment: .topTrailing) {
                    if !filter.isEmpty {
                        Text("\(filter.count)").opFont(.caption2).monospacedDigit().foregroundStyle(c.background)
                            .padding(.horizontal, 4).frame(minWidth: 15, minHeight: 15)
                            .background(c.accent, in: Capsule())
                            .offset(x: 7, y: -6)
                    }
                }
        }
        .disabled(!app.activity.loaded)
        .accessibilityLabel("Filter")
        .accessibilityValue(filter.isEmpty ? "" : "\(filter.count) on")
    }

    private func section(_ group: Group, _ rows: [ActivityRow], now: Date) -> some View {
        let open = !folded.contains(group.rawValue)
        return VStack(alignment: .leading, spacing: 0) {
            Button {
                withAnimation(.easeInOut(duration: 0.2)) { toggle(group) }
            } label: {
                HStack(spacing: 6) {
                    OPIcon.chevronRight.view(size: 12).rotationEffect(.degrees(open ? 90 : 0))
                    Text(group.title).opFont(.footnoteMedium)
                    Text("\(rows.count)").opFont(.monoSmall).foregroundStyle(c.faintForeground)
                    Spacer(minLength: 0)
                }
                .foregroundStyle(c.mutedForeground)
                .padding(.horizontal, 4)
                .frame(minHeight: OPSize.hitTarget)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("\(group.title), \(rows.count) sessions")
            .accessibilityValue(open ? "expanded" : "collapsed")
            .accessibilityAddTraits(.isHeader)
            if open {
                VStack(spacing: 0) {
                    ForEach(Array(rows.enumerated()), id: \.element.id) { index, row in
                        if index > 0 { Rectangle().fill(c.border).frame(height: 0.5).padding(.leading, 44) }
                        ActivityRowView(app: app, row: row, now: now,
                                        selected: highlighted == row.id && (regular || listFocused), wide: listWidth >= 700) {
                            navigation.open(hostId: row.hostId, session: row.session.id, agent: row.session.agent != nil, requestId: row.session.pendingRequest?.id)
                        }
                        .id(row.id)
                    }
                }
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { listWidth = $0 }
                .padding(.horizontal, -12)
                .transition(.opacity)
            }
        }
    }
}

/// One session: the compact two-line row below 700 pt of list width, the four-column row from 700.
struct ActivityRowView: View {
    let app: AppModel
    let row: ActivityRow
    let now: Date
    var selected = false
    /// Chosen once for the whole list from its width, so rows never mix layouts.
    var wide = false
    let open: () -> Void
    @Environment(\.op) private var c

    private var state: SessionDisplayState { SessionDisplayState(row.session, stale: row.stale) }
    private var time: String { row.session.preparation?.reportedAt ?? row.session.updatedAt }
    private var commands: SessionRowCommands { SessionRowCommands(app: app, row: row) }

    var body: some View {
        Group {
            if wide { table } else { compact }
        }
        .background(selected ? c.elevated : .clear)
        .swipeActions(swipeActions, swiping: $swiping)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilityText)
        .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
        .accessibilityAction { open() }
        .accessibilityAction(named: "Stop") { if commands.canStop { commands.stop() } }
        .accessibilityAction(named: archived ? "Delete" : "Mark complete") {
            guard commands.canArchive && !commands.canStop else { return }
            if archived { confirmingDelete = true } else { commands.archive() }
        }
        .sessionRowMenu(commands, deleting: $confirmingDelete, open: open)
    }

    private var accessibilityText: String {
        let harness = Harness(row.session.harness.rawValue).displayName
        let count = row.session.archivedAt == nil ? row.session.backgroundTasks.count : 0
        let mark = app.marks[row]
        let reminder = row.session.reminder.map { $0.firedAt != nil ? "Reminder" : Schedules.instant($0.at).map { "Reminder \(Reminders.label($0, now: now))" } ?? "Reminder" }
        return [mark.flagged ? "Flagged" : nil, harness, row.title, mark.pinned ? "Pinned" : nil, reminder, state.label, row.stale ? "Reconnecting…" : row.machine,
                row.session.repositories?.first.flatMap { $0.github ?? $0.root } ?? row.shortFolder,
                row.session.pullRequests?.last.map { "Pull request \($0.number), \($0.state.rawValue), \($0.repo)" }, RelativeTime.long(time, now: now),
                count > 0 ? "\(count) in background" : nil].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")
    }

    private var mark: some View {
        OPSessionIcon(harness: Harness(row.session.harness.rawValue),
                      agent: row.session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl), iconColor: $0.iconColor) },
                      size: .inline, dim: row.session.status == "idle", working: state.live,
                      count: row.session.archivedAt == nil ? row.session.backgroundTasks.count : 0)
    }

    private var compact: some View {
        // The word shows for setup and for anything needing attention; Working and Idle say it with the mark.
        let said = row.session.preparation != nil || (!state.live && state.tone != .muted)
        return HStack(spacing: 0) {
            Button(action: tapOpen) {
                HStack(spacing: 8) {
                    mark
                    VStack(alignment: .leading, spacing: 0) {
                        HStack(spacing: 8) {
                            titled(Text(row.title).opFont(.bodyStrong).foregroundStyle(c.foreground).lineLimit(1), wide: false)
                            Spacer(minLength: 0)
                            if said {
                                HStack(spacing: 6) {
                                    Circle().frame(width: 6, height: 6).pulsing(state.live)
                                    Text(state.label).opFont(state.tone == .muted ? .footnoteMedium : .footnoteStrong)
                                }
                                .foregroundStyle(OutpostTone(state.tone).color(c))
                                .fixedSize()
                            }
                        }
                        HStack(spacing: 8) {
                            ActivityLocation(row: row)
                            Spacer(minLength: 0)
                            Text((row.stale ? "Last report " : "") + RelativeTime.short(time, now: now))
                                .opFont(.monoSmall).foregroundStyle(c.faintForeground).fixedSize()
                        }
                    }
                }
                .padding(.vertical, 7)
                .padding(.horizontal, 12)
                .frame(minHeight: 48)
                .contentShape(Rectangle())
            }
            .buttonStyle(OPRowButtonStyle())
        }
    }

    private var table: some View {
        HStack(spacing: 16) {
            Button(action: tapOpen) {
                HStack(spacing: 16) {
                    HStack(spacing: 12) {
                        OPSessionIcon(harness: Harness(row.session.harness.rawValue),
                                      agent: row.session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl), iconColor: $0.iconColor) },
                                      size: .md, tinted: false, dim: row.session.status == "idle", working: state.live,
                                      count: row.session.archivedAt == nil ? row.session.backgroundTasks.count : 0)
                        VStack(alignment: .leading, spacing: 4) {
                            titled(Text(row.title).opFont(.bodyMedium).foregroundStyle(c.foreground).lineLimit(1), wide: true)
                            HStack(alignment: .center, spacing: 6) {
                                Text(row.stale ? "Reconnecting…" : row.machine).lineLimit(1).fixedSize()
                                if row.session.repositories?.first != nil || row.session.pullRequests?.last != nil {
                                    Text("·")
                                    ActivityRepositoryChips(row: row)
                                } else if !row.shortFolder.isEmpty {
                                    Text("·")
                                    Text(verbatim: row.shortFolder).lineLimit(1).truncationMode(.middle)
                                }
                            }
                            .opFont(.footnote).foregroundStyle(c.mutedForeground)
                        }
                    }
                    .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
                    OPStatusPill(tone: OutpostTone(state.tone), label: state.label, live: state.live, medium: state.tone == .muted)
                        .frame(minWidth: 120, alignment: .leading)
                    Text((row.stale ? "Last report " : "") + RelativeTime.long(time, now: now))
                        .opFont(.mono).foregroundStyle(c.mutedForeground).lineLimit(1)
                        .frame(width: 140, alignment: .leading)
                }
                .padding(.vertical, 14)
                .padding(.horizontal, 12)
                .contentShape(Rectangle())
            }
            .buttonStyle(OPRowButtonStyle())
        }
    }

    /// A flag before the title; a pin and a reminder after it. The reminder's time shows in the wide row.
    private func titled(_ title: some View, wide: Bool) -> some View {
        let mark = app.marks[row]
        return HStack(spacing: 4) {
            if mark.flagged { OPIcon.symbol("flag.fill").view(size: 10).foregroundStyle(c.warning) }
            title
            if mark.pinned { OPIcon.symbol("pin").view(size: 10).rotationEffect(.degrees(45)).foregroundStyle(c.faintForeground) }
            if let reminder = row.session.reminder {
                if reminder.firedAt != nil {
                    HStack(spacing: 3) {
                        OPIcon.symbol("bell.badge").view(size: 10)
                        Text("Reminder").opFont(.caption2)
                    }
                    .foregroundStyle(c.accent).fixedSize()
                } else {
                    HStack(spacing: 3) {
                        OPIcon.symbol("alarm").view(size: 10)
                        if wide, let at = Schedules.instant(reminder.at) { Text(Reminders.label(at, now: now)).opFont(.monoSmall) }
                    }
                    .foregroundStyle(c.faintForeground).fixedSize()
                }
            }
        }
    }

    private var archived: Bool { row.session.archivedAt != nil }

    @State private var swiping = false
    @State private var confirmingDelete = false

    /// The row's button still sees the touch that ends a swipe; that touch must not open the session.
    private func tapOpen() {
        if !swiping { open() }
    }

    private var swipeActions: [SwipeAction] {
        let commands = commands
        if commands.canStop { return [SwipeAction(id: "stop", title: "Stop", icon: .symbol("stop.circle"), tint: { $0.danger }, perform: commands.stop)] }
        guard commands.canArchive else { return [] }
        if archived { return [SwipeAction(id: "delete", title: "Delete", icon: .trash2, tint: { $0.danger }, perform: { confirmingDelete = true })] }
        guard commands.idle else { return [] }
        return [SwipeAction(id: "archive", title: "Complete", icon: .circleCheck, tint: { $0.accent }, perform: commands.archive)]
    }
}

/// Swipe a row left to reveal its actions; a long swipe runs the outermost one.
struct SwipeAction: Identifiable {
    let id: String
    let title: String
    let icon: OPIcon
    let tint: (OutpostColors) -> Color
    let perform: () -> Void
}

private struct SwipeActions: ViewModifier {
    let actions: [SwipeAction]
    @Binding var swiping: Bool
    @State private var offset: CGFloat = 0
    @State private var settled: CGFloat = 0
    @State private var stage = Stage.closed
    @Environment(\.op) private var c

    private enum Stage { case closed, open, run }

    private let slot: CGFloat = 64
    private var reveal: CGFloat { slot * CGFloat(actions.count) }
    private var commit: CGFloat { reveal + 140 }

    func body(content: Content) -> some View {
        if actions.isEmpty {
            content
        } else {
            content
                .background(c.background)
                .overlay {
                    if settled < 0 { Color.clear.contentShape(Rectangle()).onTapGesture { snap(to: 0) } }
                }
                .offset(x: offset)
                .background(alignment: .trailing) {
                    HStack(spacing: 0) {
                        ForEach(Array(actions.enumerated()), id: \.element.id) { index, action in
                            let last = index == actions.count - 1
                            let running = last && stage == .run
                            Button { run(action) } label: {
                                action.icon.view(size: 20)
                                .foregroundStyle(action.tint(c))
                                .opacity(stage == .closed && settled == 0 ? 0.4 : 1)
                                .scaleEffect(running ? 1.15 : 1)
                                .frame(width: last ? max(slot, -offset - slot * CGFloat(actions.count - 1)) : slot)
                                .frame(maxHeight: .infinity)
                                .background(running ? action.tint(c).opacity(0.18) : c.elevated)
                                .animation(.snappy(duration: 0.15), value: stage)
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .opacity(offset < 0 ? 1 : 0)
                    .accessibilityHidden(true)
                }
                .clipped()
                .simultaneousGesture(
                    DragGesture(minimumDistance: 16)
                        .onChanged { value in
                            guard abs(value.translation.width) > abs(value.translation.height) else { return }
                            swiping = true
                            offset = min(0, settled + value.translation.width)
                            let next: Stage = offset < -commit ? .run : offset < -reveal / 2 ? .open : .closed
                            if next != stage {
                                if next == .run { UIImpactFeedbackGenerator(style: .rigid).impactOccurred() }
                                else if next == .open, stage == .closed { UIImpactFeedbackGenerator(style: .light).impactOccurred() }
                                stage = next
                            }
                        }
                        .onEnded { value in
                            Task { try? await Task.sleep(for: .milliseconds(300)); swiping = false }
                            let reached = stage
                            stage = .closed
                            guard abs(value.translation.width) > abs(value.translation.height) else { return snap(to: settled) }
                            if reached == .run, let outer = actions.last { return run(outer) }
                            snap(to: reached == .open ? -reveal : 0)
                        }
                )
        }
    }

    private func snap(to x: CGFloat) {
        withAnimation(.snappy(duration: 0.25)) { offset = x }
        settled = x
    }

    private func run(_ action: SwipeAction) {
        UIImpactFeedbackGenerator(style: .medium).impactOccurred()
        snap(to: 0)
        action.perform()
    }
}

extension View {
    func swipeActions(_ actions: [SwipeAction], swiping: Binding<Bool>) -> some View {
        modifier(SwipeActions(actions: actions, swiping: swiping))
    }
}
