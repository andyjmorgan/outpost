import OutpostModel
import OutpostTransport
import SwiftUI

/// Every named agent's schedule and pending wake, read from its machine, with what the server holds for the rest.
struct TriggersScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @State private var agents: AgentsModel
    @State private var states: [String: AgentScheduleState] = [:]
    @State private var read = false
    @State private var named: [String: [NamedSchedule]] = [:]
    @State private var failures: [String: String] = [:]
    @State private var namedEditor: NamedTarget?
    struct NamedTarget: Identifiable {
        let row: ActivityRow
        let schedule: NamedSchedule
        var history = false
        var id: String { row.id + "/" + schedule.id }
    }
    private enum RecurringRow: Identifiable {
        case named(NamedTarget), legacy(Triggers.Schedule)
        var id: String { switch self { case .named(let value): value.id; case .legacy(let value): value.id } }
        var paused: Bool { switch self { case .named(let value): value.schedule.spec.paused == true; case .legacy(let value): value.paused } }
        var next: Date { switch self { case .named(let value): value.schedule.nextAt.flatMap(Schedules.instant) ?? .distantFuture; case .legacy(let value): value.next ?? .distantFuture } }
    }
    private struct ScheduleRead: Sendable {
        let id: String
        var state: AgentScheduleState?
        var named: [NamedSchedule]?
        var error: String?
    }
    @State private var busy: String?
    @State private var confirming: Confirm?
    @State private var elsewhere: [Elsewhere] = []
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c

    init(app: AppModel, navigation: AppNavigation) {
        self.app = app
        self.navigation = navigation
        _agents = State(initialValue: AgentsModel(backend: .live(app.transport.manager)))
    }

    enum Confirm: Identifiable {
        case off(Triggers.Schedule), wake(Triggers.Wake)
        var id: String {
            switch self {
            case .off(let s): s.id
            case .wake(let w): w.id
            }
        }
    }

    struct Elsewhere: Identifiable, Equatable {
        let id: String
        let name: String
        let online: Bool
        let timers: TimerSummary
    }

    private var hosts: [String: ActivityHost] {
        Dictionary(app.activity.hosts.map { ($0.hostId, $0) }) { a, _ in a }
    }

    /// Agents whose machine will show this device their schedule: steer access on a connected machine.
    private var sources: [ActivityRow] {
        let hosts = hosts
        return app.activity.rows.filter { $0.session.agent != nil && !$0.stale && hosts[$0.hostId]?.manageSchedules == true }
    }

    private var sourceKey: String { sources.map(\.id).sorted().joined(separator: ",") }

    private var readable: Set<String> { Set(app.activity.hosts.filter(\.manageSchedules).map(\.hostId)) }

    var body: some View {
        let lists = Triggers.lists(sources.compactMap { row in states[row.id].map { (row, $0) } })
        let recurring = (sources.flatMap { row in (named[row.id] ?? []).map { RecurringRow.named(NamedTarget(row: row, schedule: $0)) } } + lists.schedules.map(RecurringRow.legacy)).sorted {
            if $0.paused != $1.paused { return !$0.paused }
            if $0.next != $1.next { return $0.next < $1.next }
            return $0.id < $1.id
        }
        TimelineView(.periodic(from: .now, by: 30)) { context in
            PageScroll {
                if regular { OPPageHeader(title: "Triggers") { EmptyView() } }
                ForEach(failures.keys.sorted(), id: \.self) { key in Text(failures[key] ?? "").foregroundStyle(c.danger) }
                if recurring.isEmpty, lists.wakes.isEmpty, elsewhere.isEmpty {
                    OPListCard {
                        let loading = !app.activity.loaded || (!sources.isEmpty && !read)
                        OPListEmpty(icon: .symbol("timer"), title: loading ? "Loading triggers…" : "Nothing scheduled") { EmptyView() }
                    }
                }
                if !recurring.isEmpty {
                    TriggerGroup(title: "Schedules", count: recurring.count) {
                        ForEach(recurring) { entry in
                            switch entry {
                            case .named(let value): namedRow(context.date, value.row, value.schedule)
                            case .legacy(let value): schedule(context.date, value)
                            }
                        }
                    }
                }
                if !lists.wakes.isEmpty {
                    TriggerGroup(title: "Pending wakes", count: lists.wakes.count) {
                        ForEach(lists.wakes) { wake(context.date, $0) }
                    }
                }
                if !elsewhere.isEmpty {
                    TriggerGroup(title: elsewhere.allSatisfy { !$0.online } ? "Offline" : "Not shown here", count: elsewhere.count) {
                        ForEach(elsewhere) { other(context.date, $0) }
                    }
                }
            }
        }
        .refreshable { await load() }
        .task(id: sourceKey) {
            while !Task.isCancelled {
                await load()
                try? await Task.sleep(for: .seconds(60))
            }
        }
        .task(id: readable) { await loadElsewhere() }
        .sheet(item: $namedEditor) { target in
            if let backend = agents.backend.named {
                NavigationStack {
                    if target.history { NamedScheduleHistory(backend: backend, host: target.row.hostId, session: target.row.session.id, scheduleID: target.schedule.id) } else { NamedScheduleForm(backend: backend, host: target.row.hostId, session: target.row.session.id, saved: target.schedule, enabled: app.multipleAgentSchedulesOn, compact: hosts[target.row.hostId]?.compactSchedules == true) { Task { await load() } } }
                }
            }
        }
        .sheet(item: $agents.editor) { editor in
            AgentEditorSheet(model: editor, onDeleted: {}, onCreated: { _, _ in })
                .onDisappear { Task { await load() } }
        }
        .confirmationDialog(confirmTitle, isPresented: Binding(get: { confirming != nil }, set: { if !$0 { confirming = nil } }),
                            titleVisibility: .visible, presenting: confirming) { confirm in
            switch confirm {
            case .off(let s): Button("Turn off", role: .destructive) { act(s.id, s.row) { try await turnOff(s) } }
            case .wake(let w): Button("Cancel wake", role: .destructive) { act(w.id, w.row) { try await cancel(w) } }
            }
            Button("Keep", role: .cancel) {}
        } message: { confirm in
            switch confirm {
            case .off: Text("The schedule is removed from the machine. Pause it instead to keep it for later.")
            case .wake: Text("It is removed from the machine and will not run.")
            }
        }
    }

    private var confirmTitle: String {
        switch confirming {
        case .off(let s): "Turn off \(s.row.title)’s schedule?"
        case .wake(let w): "Cancel this wake for \(w.row.title)?"
        case nil: ""
        }
    }

    // MARK: Rows

    private func schedule(_ now: Date, _ s: Triggers.Schedule) -> some View {
        let host = hosts[s.row.hostId]
        let canPause = host?.pauseSchedules == true
        return TriggerRow(row: s.row, sub: Text(s.repeats), time: s.paused ? "paused" : s.next.map { Triggers.when($0, now: now) } ?? "—",
                          dim: s.paused, busy: busy == s.id || agents.opening == s.row.id, onOpen: { edit(s.row) }) {
            Button { act(s.id, s.row) { try await setPaused(s, !s.paused) } } label: {
                OutlineSwitch(isOn: !s.paused).frame(width: 44, height: 44).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(!canPause || busy == s.id)
            .accessibilityLabel("\(s.row.title)’s schedule")
            .accessibilityValue(s.paused ? "Paused" : "Active")
            .accessibilityHint(canPause ? "" : "Update Outpost on \(s.row.machine) to pause schedules.")
        } menu: {
            Button("Edit", systemImage: "pencil") { edit(s.row) }
            if canPause {
                Button(s.paused ? "Resume" : "Pause", systemImage: s.paused ? "play" : "pause") {
                    act(s.id, s.row) { try await setPaused(s, !s.paused) }
                }
            }
            Button("Turn off", systemImage: "power", role: .destructive) { confirming = .off(s) }
        }
    }

    private func wake(_ now: Date, _ w: Triggers.Wake) -> some View {
        TriggerRow(row: w.row, sub: w.message.isEmpty ? Text("Fixed reminder").italic() : Text(w.message),
                   time: Triggers.when(w.at, now: now), busy: busy == w.id) {
            EmptyView()
        } menu: {
            Button("Cancel wake", systemImage: "xmark", role: .destructive) { confirming = .wake(w) }
        }
    }

    private func other(_ now: Date, _ e: Elsewhere) -> some View {
        let next = Schedules.instant(e.timers.nextAt)
        let sub = "\(e.timers.count) timer\(e.timers.count == 1 ? "" : "s") registered. "
            + (e.online ? "Seeing them needs steer access or a newer Outpost." : "Details are on the machine.")
        return TriggerLine(mark: {
            Circle().fill(e.online ? c.faintForeground : c.warning).frame(width: 8, height: 8).frame(width: 32, height: 32)
        }, title: e.name, sub: Text(sub), machine: nil,
           time: next.map { $0 <= now ? "runs when back" : "next " + Triggers.when($0, now: now) } ?? "—")
    }

    // MARK: Reading and changing

    private func load() async {
        let backend = agents.backend
        let currentSources = sources
        let currentHosts = hosts
        let ids = Set(currentSources.map(\.id))
        states = states.filter { ids.contains($0.key) }
        named = named.filter { ids.contains($0.key) }
        failures = failures.filter { ids.contains($0.key) }
        await withTaskGroup(of: ScheduleRead.self) { group in
            for row in currentSources {
                let multiple = currentHosts[row.hostId]?.multiSchedules == true
                group.addTask {
                    do {
                        if multiple, let api = backend.named {
                            async let schedules = api.list(row.hostId, row.session.id)
                            async let wakes = api.wakes(row.hostId, row.session.id)
                            return try await ScheduleRead(id: row.id, state: AgentScheduleState(schedule: nil, revision: "", wakes: wakes), named: schedules)
                        }
                        return try await ScheduleRead(id: row.id, state: backend.readSchedule(row.hostId, row.session.id))
                    } catch { return ScheduleRead(id: row.id, error: "\(row.title): \(AgentsBackend.refusal(error))") }
                }
            }
            for await result in group {
                guard !Task.isCancelled else { continue }
                if let error = result.error { failures[result.id] = error }
                else { states[result.id] = result.state; named[result.id] = result.named; failures.removeValue(forKey: result.id) }
            }
        }
        self.read = true
    }

    private func namedRow(_ now: Date, _ row: ActivityRow, _ schedule: NamedSchedule) -> some View {
        let paused = schedule.spec.paused == true
        return TriggerRow(row: row, sub: Text("\(row.title) · \(namedScheduleSummary(schedule.spec))"), time: paused ? "paused" : schedule.nextAt.flatMap(Schedules.instant).map { Triggers.when($0, now: now) } ?? "—", title: schedule.spec.name,
                          dim: paused, busy: busy == schedule.id, onOpen: { namedEditor = NamedTarget(row: row, schedule: schedule) }) {
            Button {
                act(schedule.id, row) {
                    guard let backend = agents.backend.named else { return }
                    _ = try await backend.update(row.hostId, ScheduleMutationParams(sessionId: row.session.id, id: schedule.id, revision: schedule.revision, requestId: UUID().uuidString, patch: NamedSchedulePatch(paused: !paused)))
                }
            } label: { OutlineSwitch(isOn: !paused).frame(width: 44, height: 44) }
            .buttonStyle(.plain).disabled(busy != nil || (paused && !app.multipleAgentSchedulesOn))
            .accessibilityLabel("\(schedule.spec.name) enabled")
            .accessibilityValue(paused ? "Paused" : "Active")
        } menu: {
            Button("Edit", systemImage: "pencil") { namedEditor = NamedTarget(row: row, schedule: schedule) }
            Button("History", systemImage: "clock") { namedEditor = NamedTarget(row: row, schedule: schedule, history: true) }
        }
    }

    private func loadElsewhere() async {
        let relay = app.transport.relay
        guard let hosts = try? await relay.hosts(), let timers = try? await relay.timers() else { return }
        let readable = readable
        elsewhere = timers.compactMap { t in
            guard let host = hosts.first(where: { $0.hostId == t.device }), !readable.contains(host.hostId) else { return nil }
            return Elsewhere(id: host.hostId, name: app.machineName(host.hostId, relay: host), online: host.online, timers: t)
        }
    }

    private func act(_ key: String, _ row: ActivityRow, _ change: @escaping () async throws -> Void) {
        busy = key
        Task {
            defer { busy = nil }
            do {
                try await change()
                UINotificationFeedbackGenerator().notificationOccurred(.success)
            } catch {
                app.toasts.show(OPToast(id: "triggers-error", kind: .error, title: AgentsBackend.refusal(error)))
                UINotificationFeedbackGenerator().notificationOccurred(.error)
            }
            await load()
        }
    }

    private func setPaused(_ s: Triggers.Schedule, _ paused: Bool) async throws {
        var spec = s.spec
        spec.paused = paused
        _ = try await agents.backend.setSchedule(s.row.hostId, AgentsSetScheduleParams(sessionId: s.row.session.id, schedule: spec,
                                                                                        revision: s.state.revision))
    }

    private func turnOff(_ s: Triggers.Schedule) async throws {
        _ = try await agents.backend.setSchedule(s.row.hostId, AgentsSetScheduleParams(sessionId: s.row.session.id, cancel: true,
                                                                                        revision: s.state.revision))
    }

    private func cancel(_ w: Triggers.Wake) async throws {
        try await agents.backend.cancelWake(w.row.hostId, w.row.session.id, w.wakeId)
    }

    private func edit(_ row: ActivityRow) {
        let item = AgentListItem(row: row, host: hosts[row.hostId], favorite: app.favorites.contains(row), migration: app.agentMigrationOn, namedSchedules: app.multipleAgentSchedulesOn)
        Task {
            if let refusal = await agents.edit(item, session: row.session, tab: .schedule) {
                app.toasts.show(OPToast(id: "triggers-error", kind: .error, title: refusal))
                UINotificationFeedbackGenerator().notificationOccurred(.error)
            }
        }
    }
}

/// A folding heading over its rows, as Activity's groups.
private struct TriggerGroup<Content: View>: View {
    let title: String
    let count: Int
    @ViewBuilder var content: Content
    @State private var open = true
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button {
                withAnimation(.easeInOut(duration: 0.2)) { open.toggle() }
            } label: {
                HStack(spacing: 6) {
                    OPIcon.chevronRight.view(size: 12).rotationEffect(.degrees(open ? 90 : 0))
                    Text(title).opFont(.footnoteMedium)
                    Text("\(count)").opFont(.monoSmall).foregroundStyle(c.faintForeground)
                    Spacer(minLength: 0)
                }
                .foregroundStyle(c.mutedForeground)
                .padding(.horizontal, 4)
                .frame(minHeight: OPSize.hitTarget)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("\(title), \(count)")
            .accessibilityValue(open ? "expanded" : "collapsed")
            .accessibilityAddTraits(.isHeader)
            if open {
                OPPlainList(inset: 56) { content }
                    .padding(.horizontal, -12)
                    .transition(.opacity)
            }
        }
    }
}

/// An agent's trigger: its mark, name and one muted line, then the machine and time, a switch and a menu.
private struct TriggerRow<Control: View, Menu: View>: View {
    let row: ActivityRow
    let sub: Text
    let time: String
    var title: String? = nil
    var dim = false
    var busy = false
    var onOpen: (() -> Void)?
    @ViewBuilder var control: Control
    @ViewBuilder var menu: Menu
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 0) {
            Group {
                if let onOpen {
                    Button(action: onOpen) { line }
                        .buttonStyle(OPRowButtonStyle())
                        .accessibilityHint("Edits the schedule")
                } else {
                    line
                }
            }
            .opacity(dim ? 0.6 : 1)
            control
            SwiftUI.Menu { menu } label: {
                ZStack {
                    if busy { ProgressView().controlSize(.small) } else { OPIcon.symbol("ellipsis").view(size: 14) }
                }
                .foregroundStyle(c.mutedForeground)
                .frame(width: OPSize.hitTarget, height: OPSize.hitTarget)
                .contentShape(Rectangle())
            }
            .disabled(busy)
            .accessibilityLabel("Actions for \(row.title)")
        }
        .padding(.trailing, 4)
        .contextMenu { menu }
    }

    private var line: some View {
        TriggerLine(mark: {
            OPSessionIcon(harness: Harness(row.session.harness.rawValue),
                          agent: row.session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl), iconColor: $0.iconColor) },
                          size: .row)
        }, title: title ?? row.title, sub: sub, machine: row.machine, time: time)
    }
}

/// Narrower than 700 pt the machine and time join the second line; wider, they take columns.
private struct TriggerLine<Mark: View>: View {
    @ViewBuilder var mark: Mark
    let title: String
    let sub: Text
    let machine: String?
    let time: String
    @State private var width: CGFloat = 0
    @Environment(\.op) private var c

    var body: some View {
        let wide = width >= 700
        HStack(spacing: 12) {
            mark
            VStack(alignment: .leading, spacing: 1) {
                Text(title).opFont(.bodyStrong).foregroundStyle(c.foreground)
                sub.opFont(.caption).foregroundStyle(c.mutedForeground)
                if !wide { Text(machine.map { "\($0) · \(time)" } ?? time).opFont(.caption).foregroundStyle(c.faintForeground) }
            }
            .lineLimit(1)
            .frame(maxWidth: .infinity, alignment: .leading)
            if wide {
                Text(machine ?? "").opFont(.body).foregroundStyle(c.mutedForeground).lineLimit(1)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Text(time).opFont(.mono).foregroundStyle(c.mutedForeground).lineLimit(1)
                    .frame(width: 144, alignment: .leading)
            }
        }
        .padding(.vertical, 10)
        .padding(.leading, 12)
        .frame(minHeight: wide ? 67 : 56)
        .contentShape(Rectangle())
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
        .accessibilityElement(children: .combine)
    }
}
