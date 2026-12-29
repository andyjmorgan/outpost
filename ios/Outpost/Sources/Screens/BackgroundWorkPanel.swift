import OutpostModel
import OutpostTransport
import OutpostWire
import SwiftUI

/// The strip on Activity: how much runs in the background, across how many machines. Shown only while something
/// runs (the `background_work` Labs switch, iPhone only).
struct BackgroundWorkStrip: View {
    let work: BackgroundWork
    let open: @MainActor () -> Void
    @Environment(\.op) private var c

    var body: some View {
        Button(action: open) {
            HStack(spacing: 8) {
                Circle().fill(c.accent).frame(width: OPSize.dot, height: OPSize.dot).pulsing()
                Text(work.summary.count).opFont(.calloutMedium).foregroundStyle(c.foreground)
                Spacer(minLength: 8)
                Text(work.summary.machines).opFont(.mono).foregroundStyle(c.mutedForeground)
                OPIcon.chevronRight.view(size: 12).foregroundStyle(c.mutedForeground)
            }
            .padding(.horizontal, OPSpace.xl)
            .padding(.vertical, OPSpace.md)
            .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.xl))
            .opBorder(c.border, radius: OPRadius.xl)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .frame(minHeight: OPSize.hitTarget)
        .accessibilityLabel("\(work.summary.count) on \(work.summary.machines)")
        .accessibilityHint("Shows what is running")
    }
}

/// The sheet the strip opens: running work grouped by machine, then what ended recently, folded.
struct BackgroundWorkSheet: View {
    let app: AppModel
    let navigation: AppNavigation
    @Environment(\.dismiss) private var dismiss
    @State private var path: [String] = []

    private var work: BackgroundWork { BackgroundWork(rows: app.activity.rows) }

    var body: some View {
        NavigationStack(path: $path) {
            BackgroundWorkList(work: work, open: open, stop: stop)
                .navigationTitle("Background")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar { ToolbarItem(placement: .topBarTrailing) { OPCloseButton() } }
                .navigationDestination(for: String.self) { id in
                    if let item = work.item(id) ?? opened[id] {
                        BackgroundWorkDetail(app: app, item: item) { openSession(item) }
                    }
                }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }

    /// What was opened, so its detail stays when the task ends and leaves the list.
    @State private var opened: [String: BackgroundWorkItem] = [:]

    private func open(_ item: BackgroundWorkItem) {
        opened[item.id] = item
        path.append(item.id)
    }

    private func openSession(_ item: BackgroundWorkItem) {
        dismiss()
        navigation.open(hostId: item.hostId, session: item.sessionId, agent: item.agent)
    }

    private func stop(_ item: BackgroundWorkItem) async {
        let manager = app.transport.manager, host = item.hostId
        let commands = SessionCommands(sessionId: item.sessionId) { try await manager.connect(host) }
        do { _ = try await commands.stopTask(item.task.id) } catch {
            app.toasts.show(OPToast(id: "stop-\(item.id)", kind: .error,
                                    title: (error as? OutpostTransport.RpcError)?.message ?? "The machine is not reachable right now."))
        }
    }
}

/// The list itself, apart from where its data comes from, so the gallery can draw every state.
struct BackgroundWorkList: View {
    let work: BackgroundWork
    var preview = false
    var recentOpen = false
    var open: @MainActor (BackgroundWorkItem) -> Void = { _ in }
    let stop: @MainActor (BackgroundWorkItem) async -> Void
    @State private var showsRecent: Bool?
    @State private var stopping: Set<String> = []
    @Environment(\.op) private var c

    private var recentShown: Bool { showsRecent ?? recentOpen }

    var body: some View {
        TimelineView(.periodic(from: .now, by: 1)) { context in
            List {
                if work.isEmpty {
                    OPListEmpty(icon: .layers, title: "Nothing in the background",
                                hint: "Commands and subagents a session leaves running show here.") { EmptyView() }
                        .listRowBackground(Color.clear)
                        .listRowSeparator(.hidden)
                }
                ForEach(work.machines) { machine in
                    Section {
                        ForEach(machine.items) { item in
                            row(item, now: context.date)
                        }
                    } header: {
                        header(machine)
                    }
                }
                if !work.recent.isEmpty {
                    Section {
                        if recentShown {
                            ForEach(work.recent) { item in row(item, now: context.date) }
                        }
                    } header: {
                        recentHeader
                    }
                }
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            .background(c.card)
        }
    }

    private func header(_ machine: BackgroundWorkMachine) -> some View {
        HStack(spacing: 8) {
            Circle().fill(c.success).frame(width: OPSize.dot, height: OPSize.dot)
            Text(machine.machine).opFont(.footnoteStrong).foregroundStyle(c.foreground)
            Spacer(minLength: 8)
            Text("\(machine.items.count)").opFont(.mono).foregroundStyle(c.mutedForeground)
        }
        .textCase(nil)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }

    private var recentHeader: some View {
        Button { withAnimation(.snappy(duration: 0.2)) { showsRecent = !recentShown } } label: {
            HStack(spacing: 8) {
                (recentShown ? OPIcon.chevronDown : OPIcon.chevronRight).view(size: 12)
                Text("Recent").opFont(.footnoteMedium)
                Spacer(minLength: 8)
                Text("\(work.recent.count)").opFont(.mono)
            }
            .foregroundStyle(c.mutedForeground)
            .frame(minHeight: OPSize.hitTarget)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .textCase(nil)
        .accessibilityLabel(recentShown ? "Hide recent" : "Show \(work.recent.count) recent")
    }

    private func row(_ item: BackgroundWorkItem, now: Date) -> some View {
        Button { if !preview { open(item) } } label: {
            BackgroundWorkRow(item: item, now: now, stopping: stopping.contains(item.id))
        }
        .buttonStyle(.plain)
        .listRowBackground(c.card)
        .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
        .listRowSeparatorTint(c.border)
        .swipeActions(edge: .trailing) {
            if stoppable(item) {
                Button("Stop", role: .destructive) { stopNow(item) }.tint(c.danger)
            }
        }
        .accessibilityAction(named: "Stop") { if stoppable(item) { stopNow(item) } }
    }

    private func stoppable(_ item: BackgroundWorkItem) -> Bool {
        item.running && (item.task.canStop ?? true) && !stopping.contains(item.id)
    }

    private func stopNow(_ item: BackgroundWorkItem) {
        guard !preview else { return }
        stopping.insert(item.id)
        Task {
            await stop(item)
            stopping.remove(item.id)
        }
    }
}

/// One row: what runs, where, what it is doing, for how long, and its status as a dot and a word.
struct BackgroundWorkRow: View {
    let item: BackgroundWorkItem
    let now: Date
    var stopping = false
    @Environment(\.op) private var c

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            (item.subagent ? OPIcon.bot : OPIcon.squareTerminal).view(size: 14)
                .foregroundStyle(c.mutedForeground)
                .padding(.top, 3)
            VStack(alignment: .leading, spacing: 2) {
                Text(item.task.title)
                    .opFont(item.subagent ? .calloutMedium : .monoCode)
                    .foregroundStyle(c.foreground).lineLimit(1)
                Text(item.subtitle).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1)
                if let detail = item.detail {
                    Text(detail).opFont(.monoSmall).foregroundStyle(c.faintForeground).lineLimit(1)
                }
            }
            Spacer(minLength: 8)
            VStack(alignment: .trailing, spacing: 2) {
                Text(item.elapsed(now: now).map { RunSummary.clock($0 * 1000) } ?? "—")
                    .opFont(.mono).monospacedDigit().foregroundStyle(c.mutedForeground)
                HStack(spacing: 6) {
                    Circle().frame(width: OPSize.dot, height: OPSize.dot).pulsing(item.running && !stopping)
                    Text(stopping ? "Stopping…" : item.word).opFont(.footnoteMedium)
                }
                .foregroundStyle(tone)
                .fixedSize()
            }
        }
        .padding(.vertical, 1)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityLabel([item.task.title, item.subtitle, item.machine, item.detail, stopping ? "Stopping" : item.word,
                             item.elapsed(now: now).map { RunSummary.clock($0 * 1000) }]
            .compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", "))
    }

    private var tone: Color {
        if stopping { return c.mutedForeground }
        switch item.task.status {
        case .completed: return c.success
        case .failed: return c.danger
        case .running: return c.accent
        case nil: return item.running ? c.accent : c.mutedForeground
        default: return c.mutedForeground
        }
    }
}

/// Tapping a row: a command's details and output, or a subagent's own conversation, with a way into the session.
struct BackgroundWorkDetail: View {
    let app: AppModel
    let item: BackgroundWorkItem
    let openSession: @MainActor () -> Void
    @State private var model: SessionScreenModel?

    var body: some View {
        Group {
            if let model {
                content(model)
            } else {
                ProgressView()
            }
        }
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button("Session", action: openSession).accessibilityHint("Opens the session this runs in")
            }
        }
        .onAppear {
            guard model == nil else { return }
            let m = SessionScreenModel(hostId: item.hostId, sessionId: item.sessionId, manager: app.transport.manager)
            model = m
            m.start()
        }
        .onDisappear { model?.stop() }
    }

    /// The task as the session lists it now, so its status and latest line stay current.
    private func live(_ model: SessionScreenModel) -> SessionBackgroundTask {
        let s = model.session
        return s?.backgroundTasks.first { $0.id == item.task.id } ?? s?.recentTasks?.first { $0.id == item.task.id } ?? item.task
    }

    @ViewBuilder
    private func content(_ model: SessionScreenModel) -> some View {
        let task = live(model)
        if item.subagent {
            let items = model.view.state.items
            let card = items.first { $0.id == task.itemId } ?? SessionWork.card(task, ended: item.running ? nil : item.ended)
            ChildCanvas(item: card, children: items.filter { $0.parentItemId == card.id },
                        task: model.session?.backgroundTasks.first { $0.id == task.id }, model: model)
        } else {
            TaskDetail(task: task, model: model, ended: item.running ? nil : item.ended)
        }
    }
}
