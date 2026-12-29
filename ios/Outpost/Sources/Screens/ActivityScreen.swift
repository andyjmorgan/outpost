import OutpostModel
import OutpostTransport
import SwiftUI

struct ActivityScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c
    @State private var visitFolded: [String: Bool] = [:]
    @State private var highlighted: String?
    @State private var listWidth: CGFloat = 0
    @State private var filter = ActivityFilter()
    @State private var filtering = false
    @State private var showsBackgroundWork = false
    @State private var naming: GroupNaming?
    @State private var groupName = ""
    @State private var deleting: ActivityGroup?
    @State private var completing: ActivitySection?
    @State private var dropTarget: String?
    @FocusState private var listFocused: Bool

    struct GroupNaming: Identifiable {
        var group: ActivityGroup?
        let key = UUID()
        var id: UUID { key }
    }

    private var groupsOn: Bool { app.groupsOn }
    private var byGroups: Bool { groupsOn && app.preferences.activityByGroups }
    private var cards: Bool { groupsOn && regular && app.preferences.activityCards }

    /// Kept for the account with groups on; otherwise for this visit only.
    private var folded: [String: Bool] { groupsOn ? app.preferences.activityFolded : visitFolded }

    private func isOpen(_ s: ActivitySection) -> Bool { !ActivitySections.isFolded(s, folded: folded) }

    private func toggle(_ s: ActivitySection) {
        let fold = isOpen(s)
        guard groupsOn else { visitFolded[s.id] = fold; return }
        let toasts = app.toasts, groups = app.groups, preferences = app.preferences
        var next = folded
        if fold == s.foldedByDefault { next[s.id] = nil } else { next[s.id] = fold }
        Task {
            do {
                if s.group != nil { try await groups.setFolded(s.id, folded: fold == s.foldedByDefault ? nil : fold) }
                else { try await preferences.setActivity(folded: next) }
            } catch {
                toasts.show(OPToast(id: "activity-fold", kind: .error, title: error.localizedDescription))
            }
        }
    }

    private func groupError(_ error: Error) {
        app.toasts.show(OPToast(id: "groups", kind: .error, title: error.localizedDescription))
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
                        if groupsOn { viewToggle }
                        if groupsOn { groupByMenu.menuStyle(.button).buttonStyle(OPButtonStyle(variant: .outline, size: .small)) }
                        Button { filtering = true } label: {
                            Label(filter.isEmpty ? "Filter" : "Filter · \(filter.count)", systemImage: "line.3.horizontal.decrease")
                        }
                        .opStyle(filter.isEmpty ? .outline : .accentOutline, size: .small)
                        .disabled(!app.activity.loaded)
                        hintedNewSession(
                            Button { navigation.newSession = NewSessionModel(app: app) } label: { Label("New", systemImage: "plus") }
                                .opStyle(.outline, size: .small).disabled(online == 0)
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
            if !regular, app.backgroundWorkOn {
                let work = BackgroundWork(rows: app.activity.rows)
                if !work.isEmpty { BackgroundWorkStrip(work: work) { showsBackgroundWork = true } }
            }
            if !app.activity.loaded {
                Text("Loading…").opFont(.footnote).foregroundStyle(c.mutedForeground)
            } else if app.activity.machines?.total == 0 {
                OPListCard {
                    OPListEmpty(icon: .server, title: "Add a machine to get started") {
                        Button("Add") { navigation.show(.machines) }.opStyle(.outline, size: .small)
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
                        ForEach(shownSections) { section($0, now: context.date) }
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
        .sheet(isPresented: $showsBackgroundWork) { BackgroundWorkSheet(app: app, navigation: navigation) }
        .sheet(isPresented: $filtering) {
            ActivityFilterSheet(rows: app.activity.rows, hosts: app.activity.hosts, applied: filter,
                                isFlagged: app.marks.flagged) { filter = $0 }
        }
        .modifier(GroupDialogs(screen: self))
        .toolbar {
            if !regular {
                if groupsOn { ToolbarItem(placement: .primaryAction) { groupByMenu } }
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

    private var namingShown: Binding<Bool> { Binding(get: { naming != nil }, set: { if !$0 { naming = nil } }) }
    private var deletingShown: Binding<Bool> { Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }) }
    private var completingShown: Binding<Bool> { Binding(get: { completing != nil }, set: { if !$0 { completing = nil } }) }

    private var completeTitle: String {
        guard let count = completing?.rows.count else { return "" }
        return count == 1 ? "Complete 1 session?" : "Complete \(count) sessions?"
    }

    fileprivate func groupDialogs(_ content: some View) -> some View {
        content
            .alert(naming?.group == nil ? "New group" : "Rename group", isPresented: namingShown) {
                TextField("Name", text: $groupName)
                Button("Cancel", role: .cancel) {}
                Button(naming?.group == nil ? "Create" : "Rename") { saveGroupName() }
                    .disabled(ActivitySections.name(groupName) == nil)
            }
            .alert("Delete group?", isPresented: deletingShown, presenting: deleting) { group in
                Button("Cancel", role: .cancel) {}
                Button("Delete", role: .destructive) { deleteGroup(group) }
            } message: { group in
                Text("The sessions in \(group.name) stay where they are, in no group.")
            }
            .alert(completeTitle, isPresented: completingShown, presenting: completing) { section in
                Button("Cancel", role: .cancel) {}
                Button("Complete") { completeAll(section) }
            } message: { section in
                Text(completeNote(section))
            }
    }

    private func deleteGroup(_ group: ActivityGroup) {
        Task { do { try await app.groups.delete(group) } catch { groupError(error) } }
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
        shownSections.filter(isOpen).flatMap(\.rows)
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

    private var sections: [ActivitySection] {
        let rank = { (rows: [ActivityRow]) in app.marks.ranked(rows, unread: app.inboxOn) }
        guard byGroups, app.groups.loaded else { return ActivitySections.byStatus(sessions, rank: rank) }
        return ActivitySections.byGroups(sessions, groups: app.groups.groups, members: app.groups.members, rank: rank)
    }

    /// A group with nothing open stays, unless a filter is narrowing the list.
    private var shownSections: [ActivitySection] {
        sections.filter { !$0.rows.isEmpty || ($0.group != nil && filter.isEmpty) }
    }

    private var filterButton: some View {
        Button { filtering = true } label: {
            Image(systemName: "line.3.horizontal.decrease")
                .font(.system(size: 15, weight: .medium))
                .foregroundStyle(c.foreground)
                .overlay(alignment: .topTrailing) {
                    if !filter.isEmpty {
                        Text("\(filter.count)").opFont(.caption2).monospacedDigit().foregroundStyle(c.background)
                            .padding(.horizontal, 4).frame(minWidth: 15, minHeight: 15)
                            .background(c.foreground, in: Capsule())
                            .offset(x: 7, y: -6)
                    }
                }
        }
        .disabled(!app.activity.loaded)
        .accessibilityLabel("Filter")
        .accessibilityValue(filter.isEmpty ? "" : "\(filter.count) on")
    }

    @ViewBuilder private func section(_ section: ActivitySection, now: Date) -> some View {
        let open = isOpen(section)
        VStack(alignment: .leading, spacing: 0) {
            if !section.bare { heading(section, open: open) }
            if (open || section.bare), cards {
                ActivityCards {
                    ForEach(section.rows) { cardView($0, now: now) }
                }
                .padding(.top, section.bare ? 0 : 4)
                .transition(.opacity)
            } else if open || section.bare {
                VStack(spacing: 0) {
                    ForEach(Array(section.rows.enumerated()), id: \.element.id) { index, row in
                        if index > 0 { Rectangle().fill(c.border).frame(height: 0.5).padding(.leading, 44) }
                        rowView(row, now: now)
                    }
                }
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { listWidth = $0 }
                .padding(.horizontal, -12)
                .transition(.opacity)
            }
        }
        .frame(maxWidth: .infinity, minHeight: section.bare && byGroups ? OPSize.hitTarget : 0, alignment: .topLeading)
        .background(dropTarget == section.id ? c.elevated : .clear, in: RoundedRectangle(cornerRadius: OPRadius.md))
        .dropDestination(for: String.self) { items, _ in drop(items, on: section) } isTargeted: { over in
            if over { dropTarget = section.id } else if dropTarget == section.id { dropTarget = nil }
        }
    }

    @ViewBuilder private func rowView(_ row: ActivityRow, now: Date) -> some View {
        let view = ActivityRowView(app: app, row: row, now: now,
                                   selected: highlighted == row.id && (regular || listFocused), wide: listWidth >= 700) {
            navigation.open(hostId: row.hostId, session: row.session.id, agent: row.session.agent != nil, requestId: row.session.pendingRequest?.id)
        }
        .id(row.id)
        if byGroups, app.groups.loaded, row.session.archivedAt == nil {
            view.draggable("row:" + row.id) { dragPreview(row.title) }
        } else {
            view
        }
    }

    @ViewBuilder private func cardView(_ row: ActivityRow, now: Date) -> some View {
        let mark = app.marks[row]
        let open = {
            navigation.open(hostId: row.hostId, session: row.session.id, agent: row.session.agent != nil, requestId: row.session.pendingRequest?.id)
        }
        let card = ActivityCard(app: app, row: row, now: now, flagged: mark.flagged, pinned: mark.pinned,
                                unread: app.unreadSpot(row), selected: highlighted == row.id, open: open)
            .id(row.id)
        if byGroups, app.groups.loaded, row.session.archivedAt == nil {
            card.draggable("row:" + row.id) { dragPreview(row.title) }
        } else {
            card
        }
    }

    private var viewToggle: some View {
        HStack(spacing: 0) {
            ForEach([false, true], id: \.self) { on in
                let chosen = app.preferences.activityCards == on
                Button {
                    let preferences = app.preferences
                    Task { do { try await preferences.setActivity(cards: on) } catch { groupError(error) } }
                } label: {
                    Image(systemName: on ? "square.grid.2x2" : "list.bullet")
                        .font(.system(size: 12, weight: .medium))
                        .foregroundStyle(chosen ? c.foreground : c.mutedForeground)
                        .frame(width: 30, height: OPSize.controlSmall - 2)
                        .background(chosen ? c.elevated : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(on ? "Cards" : "Rows")
                .accessibilityAddTraits(chosen ? .isSelected : [])
            }
        }
        .padding(1)
        .opBorder(c.border, radius: OPRadius.lg)
        .frame(height: OPSize.controlSmall)
    }

    private func dragPreview(_ title: String) -> some View {
        Text(title).opFont(.bodyMedium).foregroundStyle(c.foreground).lineLimit(1)
            .padding(.horizontal, 12).padding(.vertical, 8)
            .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.md))
    }

    @ViewBuilder private func heading(_ section: ActivitySection, open: Bool) -> some View {
        let button = headingButton(section, open: open)
        if let group = section.group {
            button
                .contextMenu {
                    Button("Rename…", systemImage: "pencil") {
                        groupName = group.name
                        naming = GroupNaming(group: group)
                    }
                    if !section.rows.isEmpty {
                        Button("Complete all…", systemImage: "checkmark.circle") { completing = section }
                    }
                    Section {
                        Button("Delete…", systemImage: "trash", role: .destructive) { deleting = group }
                    }
                }
                .draggable("group:" + group.id) { dragPreview(group.name) }
        } else {
            button
        }
    }

    private func headingButton(_ section: ActivitySection, open: Bool) -> some View {
        let rollup = section.group.map { _ in ActivitySections.rollup(section.rows) }
        let aside = rollup.map { r in
            section.rows.isEmpty ? "No open sessions" : r.openPRs > 0 ? "\(r.openPRs) open PR\(r.openPRs == 1 ? "" : "s")" : ""
        } ?? ""
        let waiting = rollup?.waiting ?? 0
        return Button {
            withAnimation(.easeInOut(duration: 0.2)) { toggle(section) }
        } label: {
            HStack(spacing: 6) {
                OPIcon.chevronRight.view(size: 12).rotationEffect(.degrees(open ? 90 : 0))
                Text(section.label).opFont(.footnoteMedium).lineLimit(1)
                Text("\(section.rows.count)").opFont(.monoSmall).foregroundStyle(c.faintForeground)
                if !open, waiting > 0 {
                    HStack(spacing: 4) {
                        Circle().fill(c.warning).frame(width: 6, height: 6)
                        Text("\(waiting)").opFont(.caption2).monospacedDigit()
                    }
                    .foregroundStyle(c.warning)
                }
                Spacer(minLength: 0)
                if !aside.isEmpty { Text(aside).opFont(.caption).foregroundStyle(c.faintForeground) }
            }
            .foregroundStyle(c.mutedForeground)
            .padding(.horizontal, 4)
            .frame(minHeight: OPSize.hitTarget)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(section.label), \(section.rows.count) sessions")
        .accessibilityValue([open ? "expanded" : "collapsed", waiting > 0 ? "\(waiting) waiting" : nil].compactMap { $0 }.joined(separator: ", "))
        .accessibilityAddTraits(.isHeader)
    }

    private var groupByMenu: some View {
        Menu {
            Picker("Group", selection: Binding(get: { byGroups }, set: { on in
                let preferences = app.preferences, groups = app.groups
                Task {
                    do {
                        try await preferences.setActivity(byGroups: on)
                        if on, !groups.loaded { await groups.reload() }
                    } catch { groupError(error) }
                }
            })) {
                Text("Status").tag(false)
                Text("Groups").tag(true)
            }
            if byGroups {
                Section {
                    Button("New group…", systemImage: "plus") {
                        groupName = ""
                        naming = GroupNaming()
                    }
                }
            }
        } label: {
            if regular {
                Label(byGroups ? "Groups" : "Status", systemImage: "square.stack")
            } else {
                Image(systemName: "square.stack").font(.system(size: 15, weight: .medium)).foregroundStyle(c.foreground)
            }
        }
        .menuOrder(.fixed)
        .accessibilityLabel("Group")
        .accessibilityValue(byGroups ? "Groups" : "Status")
    }

    /// A row dropped on a group joins it, or on the ungrouped list leaves its group. A group dropped on another takes its place.
    private func drop(_ items: [String], on section: ActivitySection) -> Bool {
        guard byGroups, let item = items.first else { return false }
        if item.hasPrefix("row:") {
            let id = String(item.dropFirst(4))
            guard let row = app.activity.rows.first(where: { $0.id == id }), section.id != "complete" else { return false }
            let to = section.group?.id
            guard app.groups.group(of: row) != to else { return false }
            Task { do { try await app.groups.setMember(row, groupId: to) } catch { groupError(error) } }
            return true
        }
        if item.hasPrefix("group:"), let target = section.group {
            let id = String(item.dropFirst(6))
            var ids = app.groups.groups.map(\.id)
            guard id != target.id, let from = ids.firstIndex(of: id), let to = ids.firstIndex(of: target.id) else { return false }
            ids.remove(at: from)
            ids.insert(id, at: to)
            Task { do { try await app.groups.setOrder(ids) } catch { groupError(error) } }
            return true
        }
        return false
    }

    private func saveGroupName() {
        guard let naming, let name = ActivitySections.name(groupName) else { return }
        Task {
            do {
                if let group = naming.group { try await app.groups.rename(group, to: name) }
                else { try await app.groups.create(name, requestKey: naming.key) }
            } catch { groupError(error) }
        }
    }

    private func completeNote(_ section: ActivitySection) -> String {
        let waiting = section.rows.filter(\.session.needsYou)
        let working = section.rows.filter { !$0.session.needsYou && ["running", "starting"].contains($0.session.status) }
        var parts = ["Everything open in \(section.label)."]
        if waiting.count == 1 { parts.append("\(waiting[0].title) is waiting on you and will stop.") }
        if waiting.count > 1 { parts.append("\(waiting.count) are waiting on you and will stop.") }
        if working.count == 1 { parts.append("One is working and will stop.") }
        if working.count > 1 { parts.append("\(working.count) are working and will stop.") }
        parts.append("Each can be reopened.")
        return parts.joined(separator: " ")
    }

    private func completeAll(_ section: ActivitySection) {
        let manager = app.transport.manager, toasts = app.toasts
        let rows = section.rows
        Task {
            var failed = 0
            await withTaskGroup(of: Bool.self) { group in
                for row in rows {
                    group.addTask {
                        let commands = SessionCommands(sessionId: row.session.id) { try await manager.connect(row.hostId) }
                        return (try? await commands.archive(true)) != nil
                    }
                }
                for await ok in group where !ok { failed += 1 }
            }
            if failed > 0 {
                toasts.show(OPToast(id: "complete-all", kind: .error,
                                    title: "\(failed) of \(rows.count) could not be completed. Try again when their machines are online."))
            }
        }
    }
}

/// The group dialogs on Activity, apart so the page's body still type-checks quickly.
private struct GroupDialogs: ViewModifier {
    let screen: ActivityScreen

    func body(content: Content) -> some View {
        screen.groupDialogs(content)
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

    private var unread: Bool { app.unreadSpot(row) }
    private var state: SessionDisplayState { SessionDisplayState(row.session, stale: row.stale, unread: unread) }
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
                      size: .inline, dim: row.session.status == "idle" && !unread, working: state.live,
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
                                      size: .md, tinted: false, dim: row.session.status == "idle" && !unread, working: state.live,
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
            if unread { UnreadSpot() }
            title
            if mark.pinned { OPIcon.symbol("pin").view(size: 10).rotationEffect(.degrees(45)).foregroundStyle(c.faintForeground) }
            if let reminder = row.session.reminder {
                if reminder.firedAt != nil {
                    HStack(spacing: 3) {
                        OPIcon.symbol("bell.badge").view(size: 10)
                        Text("Reminder").opFont(.caption2)
                    }
                    .foregroundStyle(c.foreground).fixedSize()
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
        return [SwipeAction(id: "archive", title: "Complete", icon: .circleCheck, tint: { $0.foreground }, perform: commands.archive)]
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
