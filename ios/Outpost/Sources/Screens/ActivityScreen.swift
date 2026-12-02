import OutpostModel
import OutpostTransport
import SwiftUI

struct ActivityScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c
    @State private var foldedRaw = "complete"
    @State private var newSession: NewSessionModel?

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

    var body: some View {
        PageScroll {
            if regular {
                OPPageHeader(title: "Activity") {
                    Button { newSession = NewSessionModel(app: app) } label: { Label("New session", systemImage: "plus") }
                        .opStyle(.primary).disabled(online == 0)
                        .keyboardShortcut("n", modifiers: .command)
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
            if let m = app.activity.machines, m.unreachable > 0 {
                OPCallout(tone: .warning) {
                    Text(m.unreachable == 1 ? "1 machine isn't reachable right now." : "\(m.unreachable) machines aren't reachable right now.")
                }
            }
            if !app.activity.loaded {
                Text("Loading…").opFont(.footnote).foregroundStyle(c.mutedForeground)
            } else if app.activity.machines?.total == 0 {
                OPListCard {
                    OPListEmpty(icon: .server, title: "Add a machine to get started") {
                        Button("Add a machine") { navigation.show(.machines) }.opStyle(.accentOutline, size: .small)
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
                            let rows = sessions.filter { Group.of($0.session) == group }
                            if !rows.isEmpty { section(group, rows, now: context.date) }
                        }
                    }
                }
            }
        }
        .refreshable { await app.activity.load() }
        .sheet(item: $newSession) { model in
            NewSessionSheet(model: model) { hostId, sessionId in
                navigation.open(hostId: hostId, session: sessionId, agent: false)
            }
        }
        .toolbar {
            if !regular {
                ToolbarItem(placement: .primaryAction) {
                    Button { newSession = NewSessionModel(app: app) } label: { OPIcon.plus.view(size: 14) }
                        .disabled(online == 0)
                        .accessibilityLabel("New session")
                        .keyboardShortcut("n", modifiers: .command)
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

    /// Named agents have their own page; Activity is for plain sessions only.
    private var sessions: [ActivityRow] { app.activity.rows.filter { $0.session.agent == nil } }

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
                        ActivityRowView(app: app, row: row, now: now) {
                            navigation.open(hostId: row.hostId, session: row.session.id, agent: row.session.agent != nil)
                        }
                    }
                }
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
    let open: () -> Void
    @Environment(\.op) private var c

    private var state: SessionDisplayState { SessionDisplayState(row.session, stale: row.stale) }
    private var time: String { row.session.preparation?.reportedAt ?? row.session.updatedAt }
    private var canArchive: Bool {
        row.session.agent == nil && !row.stale && !(row.session.preparation != nil && row.session.status == "starting")
    }

    var body: some View {
        ViewThatFits(in: .horizontal) {
            table.frame(minWidth: 700)
            compact
        }
        .swipeActions(swipeActions, swiping: $swiping)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilityText)
        .accessibilityAddTraits(.isButton)
        .accessibilityAction { open() }
        .accessibilityAction(named: "Stop") { if canStop { stop() } }
        .accessibilityAction(named: archived ? "Delete" : "Mark complete") {
            guard canArchive && !canStop else { return }
            if archived { confirmingDelete = true } else { archive() }
        }
        .alert("Delete this session?", isPresented: $confirmingDelete) {
            Button("Cancel", role: .cancel) {}
            Button("Delete", role: .destructive) { delete() }
        } message: {
            Text("Its conversation is removed from the machine for good. Files it changed stay as they are.")
        }
    }

    private var accessibilityText: String {
        let harness = Harness(row.session.harness.rawValue).displayName
        let count = row.session.archivedAt == nil ? row.session.backgroundTasks.count : 0
        return [harness, row.title, state.label, row.stale ? "Reconnecting…" : row.machine,
                row.session.preparation?.branch ?? row.folder, RelativeTime.long(time, now: now),
                count > 0 ? "\(count) in background" : nil].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")
    }

    private var mark: some View {
        OPSessionIcon(harness: Harness(row.session.harness.rawValue),
                      agent: row.session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl)) },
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
                            Text(row.title).opFont(.bodyStrong).foregroundStyle(c.foreground).lineLimit(1)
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
                            Text(detail).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1)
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
                                      agent: row.session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl)) },
                                      size: .md, tinted: false, dim: row.session.status == "idle", working: state.live,
                                      count: row.session.archivedAt == nil ? row.session.backgroundTasks.count : 0)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(row.title).opFont(.bodyMedium).foregroundStyle(c.foreground).lineLimit(1)
                            Text(row.session.preparation != nil ? detail : row.machine)
                                .opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .layoutPriority(1.5)
                    Text(row.folder.isEmpty ? "—" : row.folder).opFont(.mono).foregroundStyle(c.mutedForeground)
                        .lineLimit(1).truncationMode(.middle)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .layoutPriority(1.2)
                    OPStatusPill(tone: OutpostTone(state.tone), label: state.label, live: state.live, medium: state.tone == .muted)
                        .frame(minWidth: 120, alignment: .leading)
                    Text((row.stale ? "Last report " : "") + RelativeTime.long(time, now: now))
                        .opFont(.mono).foregroundStyle(c.mutedForeground).lineLimit(1)
                        .frame(width: 140, alignment: .leading)
                }
                .padding(20)
                .contentShape(Rectangle())
            }
            .buttonStyle(OPRowButtonStyle())
        }
    }

    private var detail: String {
        [row.stale ? "Reconnecting…" : row.machine, row.session.preparation?.branch ?? row.folder]
            .filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private var archived: Bool { row.session.archivedAt != nil }

    @State private var swiping = false
    @State private var confirmingDelete = false

    private func delete() {
        let manager = app.transport.manager, hostId = row.hostId
        let commands = SessionCommands(sessionId: row.session.id) { try await manager.connect(hostId) }
        Task {
            do { _ = try await commands.delete() } catch {
                let message = (error as? RpcError)?.message ?? "The machine is not reachable right now."
                app.toasts.show(OPToast(id: "delete-\(row.id)", kind: .error, title: message))
            }
        }
    }

    /// The row's button still sees the touch that ends a swipe; that touch must not open the session.
    private func tapOpen() {
        if !swiping { open() }
    }

    private var canStop: Bool {
        !row.stale && row.session.archivedAt == nil && ["running", "starting", "waiting"].contains(row.session.status)
    }

    private var swipeActions: [SwipeAction] {
        if canStop { return [SwipeAction(id: "stop", title: "Stop", icon: .symbol("stop.circle"), tint: { $0.danger }, perform: stop)] }
        guard canArchive else { return [] }
        if archived { return [SwipeAction(id: "delete", title: "Delete", icon: .trash2, tint: { $0.danger }, perform: { confirmingDelete = true })] }
        return [SwipeAction(id: "archive", title: "Complete", icon: .circleCheck, tint: { $0.accent }, perform: archive)]
    }

    private func stop() {
        let manager = app.transport.manager, hostId = row.hostId
        let commands = SessionCommands(sessionId: row.session.id) { try await manager.connect(hostId) }
        Task {
            do { _ = try await commands.interrupt() } catch {
                let message = (error as? RpcError)?.message ?? "The machine is not reachable right now."
                app.toasts.show(OPToast(id: "stop-\(row.id)", kind: .error, title: message))
            }
        }
    }

    private func archive() {
        let manager = app.transport.manager, hostId = row.hostId, archived = archived
        let commands = SessionCommands(sessionId: row.session.id) { try await manager.connect(hostId) }
        Task {
            do { _ = try await commands.archive(!archived) } catch {
                let message = (error as? RpcError)?.message ?? "The machine is not reachable right now."
                app.toasts.show(OPToast(id: "archive-\(row.id)", kind: .error, title: message))
            }
        }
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
    @Environment(\.op) private var c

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
                            Button { run(action) } label: {
                                action.icon.view(size: 20)
                                .foregroundStyle(action.tint(c))
                                .frame(width: last ? max(slot, -offset - slot * CGFloat(actions.count - 1)) : slot)
                                .frame(maxHeight: .infinity)
                                .background(c.elevated)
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
                        }
                        .onEnded { value in
                            Task { try? await Task.sleep(for: .milliseconds(300)); swiping = false }
                            guard abs(value.translation.width) > abs(value.translation.height) else { return snap(to: settled) }
                            if settled + value.translation.width < -commit, let outer = actions.last { return run(outer) }
                            let end = settled + value.predictedEndTranslation.width
                            snap(to: end < -reveal / 2 ? -reveal : 0)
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

private extension View {
    func swipeActions(_ actions: [SwipeAction], swiping: Binding<Bool>) -> some View {
        modifier(SwipeActions(actions: actions, swiping: swiping))
    }
}
