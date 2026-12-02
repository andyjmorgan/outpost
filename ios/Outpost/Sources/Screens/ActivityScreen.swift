import OutpostModel
import OutpostTransport
import SwiftUI

struct ActivityScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c
    @SceneStorage("outpost.activity.folded") private var foldedRaw = "complete"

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
                    Button {} label: { Label("New session", systemImage: "plus") }
                        .opStyle(.primary).disabled(online == 0)
                        .keyboardShortcut("n", modifiers: .command)
                }
            }
            if let m = app.activity.machines, m.total > 0, m.online == 0 {
                OPCallout(tone: .warning) { Text("Your machines are offline.") }
            } else if let m = app.activity.machines, m.unreachable > 0 {
                OPCallout(tone: .warning) { Text("Some machines are not reachable right now.") }
            }
            if !app.activity.loaded {
                Text("Loading…").opFont(.footnote).foregroundStyle(c.mutedForeground)
            } else if app.activity.rows.isEmpty {
                OPListCard {
                    OPListEmpty(icon: .activity, title: "No sessions yet") { EmptyView() }
                }
            } else {
                TimelineView(.periodic(from: .now, by: 30)) { context in
                    VStack(alignment: .leading, spacing: regular ? 24 : 16) {
                        ForEach(Group.allCases, id: \.self) { group in
                            let rows = app.activity.rows.filter { Group.of($0.session) == group }
                            if !rows.isEmpty { section(group, rows, now: context.date) }
                        }
                    }
                }
            }
        }
        .toolbar {
            if !regular {
                ToolbarItem(placement: .primaryAction) {
                    Button {} label: { OPIcon.plus.view(size: 14) }
                        .disabled(online == 0)
                        .accessibilityLabel("New session")
                        .keyboardShortcut("n", modifiers: .command)
                }
            }
        }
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
                OPListCard {
                    ForEach(rows) { row in
                        ActivityRowView(app: app, row: row, now: now) {
                            navigation.open(hostId: row.hostId, session: row.session.id, agent: row.session.agent != nil)
                        }
                    }
                }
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
        .contextMenu {
            Button("Open", systemImage: "arrow.up.right") { open() }
            if canArchive { archiveButtonContent }
        } preview: {
            SessionPeekCard(row: row, now: now)
        }
        .swipeActions(edge: .trailing) { if canArchive { archiveButtonContent } }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilityText)
        .accessibilityAddTraits(.isButton)
        .accessibilityAction { open() }
    }

    private var accessibilityText: String {
        let harness = Harness(row.session.harness).displayName
        let count = row.session.archivedAt == nil ? row.session.backgroundTasks.count : 0
        return [harness, row.title, state.label, row.stale ? "Reconnecting…" : row.machine,
                row.session.preparation?.branch ?? row.folder, RelativeTime.long(time, now: now),
                count > 0 ? "\(count) in background" : nil].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")
    }

    private var mark: some View {
        OPSessionIcon(harness: Harness(row.session.harness),
                      agent: row.session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl)) },
                      size: .inline, dim: row.session.status == "idle", working: state.live,
                      count: row.session.archivedAt == nil ? row.session.backgroundTasks.count : 0)
    }

    private var compact: some View {
        // The word shows for setup and for anything needing attention; Working and Idle say it with the mark.
        let said = row.session.preparation != nil || (!state.live && state.tone != .muted)
        return HStack(spacing: 0) {
            Button(action: open) {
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
                .padding(.vertical, 10)
                .padding(.leading, 12)
                .padding(.trailing, 4)
                .frame(minHeight: 56)
                .contentShape(Rectangle())
            }
            .buttonStyle(OPRowButtonStyle())
            if canArchive { archiveIconButton }
        }
    }

    private var table: some View {
        HStack(spacing: 16) {
            Button(action: open) {
                HStack(spacing: 16) {
                    HStack(spacing: 12) {
                        OPSessionIcon(harness: Harness(row.session.harness),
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
            if canArchive { archiveIconButton.padding(.trailing, 8) } else { Color.clear.frame(width: 40) }
        }
    }

    private var detail: String {
        [row.stale ? "Reconnecting…" : row.machine, row.session.preparation?.branch ?? row.folder]
            .filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private var archived: Bool { row.session.archivedAt != nil }

    private var archiveIconButton: some View {
        Button { archive() } label: {
            (archived ? OPIcon.rotateCcw : OPIcon.circleCheck).view(size: 14).foregroundStyle(c.faintForeground)
                .frame(width: 32, height: 32)
                .opHitTarget()
        }
        .buttonStyle(.plain)
        .padding(.trailing, 8)
        .hoverEffect(.highlight)
        .accessibilityLabel(archived ? "Reopen" : "Mark complete")
    }

    private var archiveButtonContent: some View {
        Button(archived ? "Reopen" : "Mark complete", systemImage: archived ? "arrow.counterclockwise" : "checkmark.circle") {
            archive()
        }
        .tint(c.accent)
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

/// The sidebar hover card's content, shown here as the long-press preview.
struct SessionPeekCard: View {
    let row: ActivityRow
    let now: Date
    @Environment(\.op) private var c

    var body: some View {
        let state = SessionDisplayState(row.session, stale: row.stale)
        let s = row.session
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 10) {
                OPSessionIcon(harness: Harness(s.harness), size: .sm, tinted: false, dim: s.status == "idle", working: state.live)
                    .padding(.top, 2)
                VStack(alignment: .leading, spacing: 2) {
                    Text(row.title).opFont(.bodyMedium).foregroundStyle(c.foreground).lineLimit(2)
                    if let job = s.agent?.job { Text(job).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1) }
                }
                Spacer(minLength: 4)
                Text(state.label).opFont(.caption2).fontWeight(.medium).foregroundStyle(OutpostTone(state.tone).color(c))
            }
            VStack(alignment: .leading, spacing: 6) {
                line(.server, row.machine, mono: false)
                if let branch = s.git?.branch ?? s.preparation?.branch { line(s.git?.worktree != nil ? .folderGit2 : .gitBranch, branch, mono: true) }
                line(.folderOpen, row.folder, mono: true)
                let model = [s.model, s.effort].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
                if !model.isEmpty { line(.cpu, model, mono: false) }
                if !s.backgroundTasks.isEmpty {
                    line(.layers, s.backgroundTasks.count == 1 ? "1 background task" : "\(s.backgroundTasks.count) background tasks", mono: false)
                }
                line(.clock, "Active \(RelativeTime.long(s.updatedAt, now: now))", mono: false)
            }
            .padding(.top, 10)
            .overlay(alignment: .top) { Rectangle().fill(c.border).frame(height: 1) }
        }
        .padding(12)
        .frame(width: 288)
        .background(c.card)
    }

    private func line(_ icon: OPIcon, _ text: String, mono: Bool) -> some View {
        HStack(spacing: 8) {
            icon.view(size: 14)
            Text(text).opFont(mono ? .monoSmall : .footnote).lineLimit(1).truncationMode(.middle)
        }
        .foregroundStyle(c.mutedForeground)
    }
}
