import OutpostModel
import OutpostTransport
import SwiftUI

@MainActor final class SubagentOpener {
    let open: (String) -> Void
    init(_ open: @escaping (String) -> Void) { self.open = open }
}

extension EnvironmentValues {
    @Entry var openSubagent: SubagentOpener?
    @Entry var insideSubagent = false
}

struct SessionWork {
    let items: [SessionItem]
    let agents: [SessionItem]
    let linked: [String: SessionBackgroundTask]
    let tasks: [SessionBackgroundTask]
    let recent: [EndedTask]
    let working: Int

    init(items: [SessionItem], background: [SessionBackgroundTask], recent: [EndedTask] = []) {
        let cards = items.filter { $0.type == "subagent" && $0.parentItemId == nil }
        let cardIds = Set(cards.map(\.id))
        let byTask = Dictionary(cards.compactMap { card in card.body["agentId"]?.stringValue.map { ($0, card.id) } },
                                uniquingKeysWith: { first, _ in first })
        var linked: [String: SessionBackgroundTask] = [:]
        var taskOnly: [SessionItem] = []
        var tasks: [SessionBackgroundTask] = []
        for task in background {
            guard task.kind == "subagent" else { tasks.append(task); continue }
            if let id = task.itemId.flatMap({ cardIds.contains($0) ? $0 : nil }) ?? byTask[task.id] {
                linked[id] = task
            } else {
                let card = Self.card(task)
                linked[card.id] = task
                taskOnly.append(card)
            }
        }
        self.items = items
        agents = cards + taskOnly
        self.linked = linked
        self.tasks = tasks
        self.recent = recent
        working = cards.filter {
            linked[$0.id] != nil || ($0.status == "running" && $0.body["activity"]?.stringValue != "idle") || $0.status == "waiting"
        }.count + taskOnly.count
    }

    var recentAgents: [EndedTask] {
        recent.filter { ended in
            ended.task.kind == "subagent"
                && !agents.contains { $0.id == ended.task.itemId || $0.body["agentId"]?.stringValue == ended.task.id }
        }
    }

    var recentTasks: [EndedTask] { recent.filter { $0.task.kind != "subagent" } }

    var totalAgents: Int { agents.count + recentAgents.count }

    var isEmpty: Bool { totalAgents == 0 && tasks.isEmpty && recent.isEmpty }

    /// The pill is for what is live: running work, or a failure for a few seconds. Finished jobs stay in the panel.
    func pillShown(at now: Date) -> Bool { totalAgents > 0 || !tasks.isEmpty || failure(at: now) != nil }

    func task(for agent: SessionItem) -> SessionBackgroundTask? { linked[agent.id] }

    func agent(_ id: String) -> SessionItem? {
        agents.first { $0.id == id } ?? recentAgents.lazy.map { SessionWork.card($0.task, ended: $0.at) }.first { $0.id == id }
    }

    func outcome(_ task: SessionBackgroundTask) -> ItemStatus {
        guard let card = items.first(where: { $0.id == task.itemId }), card.status != "running" else { return .completed }
        return card.status
    }

    /// A failure stays on the pill for a few seconds, so it is noticed with the sheet shut.
    func failure(at now: Date) -> EndedTask? {
        recent.first { outcome($0.task) == .failed && now.timeIntervalSince($0.at) < 8 }
    }

    static func card(_ task: SessionBackgroundTask, ended: Date? = nil) -> SessionItem {
        var body: [String: JSONValue] = ["title": .string(task.title), "agentId": .string(task.id)]
        if let type = task.agentType { body["agentType"] = .string(type) }
        if let tools = task.tools { body["toolCount"] = .number(Double(tools)) }
        if let last = task.lastTool { body["lastTool"] = .string(last) }
        return SessionItem(id: task.itemId ?? "task:" + task.id, sessionId: "", turnId: "", ordinal: 0, type: "subagent",
                           status: ended == nil ? .running : .completed, startedAt: task.startedAt ?? "",
                           endedAt: ended.map { ISO8601DateFormatter().string(from: $0) }, body: .object(body))
    }
}

/// One card for a sub-agent, inline in the conversation and in the Sub-agents list; tapping opens its conversation.
struct SubagentCard: View {
    let item: SessionItem
    let children: [SessionItem]
    let task: SessionBackgroundTask?
    let model: SessionScreenModel
    var preview = false
    @State private var opened = false
    @Environment(\.openSubagent) private var openInPane
    @Environment(\.op) private var c

    var body: some View {
        Button { if let openInPane, !preview { openInPane.open(item.id) } else { opened = true } } label: {
            HStack(alignment: .top, spacing: 10) {
                SubagentStatus(item: item).padding(.top, 2)
                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(title).opFont(.footnoteStrong).foregroundStyle(c.foreground).lineLimit(1)
                        Spacer(minLength: 0)
                        TimelineView(.periodic(from: .now, by: 1)) { context in
                            Text(elapsed(now: context.date)).opFont(.monoSmall).monospacedDigit().foregroundStyle(c.mutedForeground)
                        }
                        OPIcon.chevronRight.view(size: 12).foregroundStyle(c.faintForeground)
                    }
                    if !identity.isEmpty {
                        Text(identity).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1)
                    }
                    HStack(spacing: 10) {
                        HStack(spacing: 4) {
                            let icons = toolIcons
                            if ToolStack.groups(icons, serverIcons: serverIcons).isEmpty {
                                OPIcon.wrench.view(size: 13).foregroundStyle(c.mutedForeground)
                            } else {
                                ToolStack(items: icons, animated: item.status == "running", serverIcons: serverIcons)
                            }
                            Text(item.body["toolCount"]?.intValue.map(String.init) ?? "–")
                                .opFont(.monoSmall).monospacedDigit().foregroundStyle(c.mutedForeground)
                        }
                        .accessibilityElement(children: .ignore)
                        .accessibilityLabel(item.body["toolCount"]?.intValue.map { "\($0) tool calls" } ?? "tool calls unavailable")
                        counter(.symbol("arrow.right.arrow.left"), item.body["turnCount"]?.intValue, label: "turns")
                        Spacer(minLength: 0)
                        if let task, item.status == "running", model.canSteer || preview {
                            StopSquare(label: "Stop \(title)") { if !preview { Task { await model.stopTask(task.id) } } }
                        }
                    }
                }
            }
            .padding(10)
            .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.md))
            .opBorder(c.border, radius: OPRadius.md)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .sheet(isPresented: $opened) {
            NavigationStack { ChildCanvas(item: item, children: children, task: task, model: model) }
                .presentationDragIndicator(.visible)
        }
    }

    private var title: String { item.body["title"]?.stringValue ?? item.body["agentType"]?.stringValue ?? "Sub-agent" }

    /// Its steps, or, before any have streamed, the last tool the task reported, as the web does.
    private var toolIcons: [SessionItem] {
        guard let last = task?.lastTool ?? item.body["lastTool"]?.stringValue,
              ToolStack.groups(children, serverIcons: serverIcons).isEmpty else { return children }
        var stand = item
        stand.type = last == "Bash" ? "command" : "tool"
        stand.body = .object(["name": .string(last)])
        return [stand]
    }

    private var serverIcons: [String: ServerIcon] { ToolIcons.serverIcons(model.view.state.items) }

    private var identity: String {
        [item.body["model"]?.stringValue, item.body["role"]?.stringValue ?? item.body["agentType"]?.stringValue]
            .compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private func elapsed(now: Date) -> String {
        guard let start = Timestamp.parse(item.startedAt) else { return "" }
        let end = item.status == "running" ? now : (item.endedAt.flatMap(Timestamp.parse) ?? now)
        return RunSummary.clock(end.timeIntervalSince(start) * 1000)
    }

    private func counter(_ icon: OPIcon, _ value: Int?, label: String) -> some View {
        HStack(spacing: 3) {
            icon.view(size: 11)
            Text(value.map(String.init) ?? "–").opFont(.monoSmall).monospacedDigit()
        }
        .foregroundStyle(c.mutedForeground)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(value.map { "\($0) \(label)" } ?? "\(label) unavailable")
    }
}

struct SubagentStatus: View {
    let item: SessionItem
    @Environment(\.op) private var c

    var body: some View {
        Group {
            switch item.status {
            case "running":
                if item.body["activity"]?.stringValue == "waiting" {
                    OPIcon.clock.view(size: 12).foregroundStyle(c.warning)
                } else {
                    Circle().fill(c.accent).frame(width: 8, height: 8).pulsing()
                }
            case "completed":
                if item.body["idleAt"] != nil && item.body["idleAt"] != .null {
                    Circle().stroke(c.mutedForeground, lineWidth: 1.5).frame(width: 8, height: 8)
                } else {
                    OPIcon.check.view(size: 12).foregroundStyle(c.mutedForeground)
                }
            case "waiting": OPIcon.clock.view(size: 12).foregroundStyle(c.warning)
            case "failed": OPIcon.circleAlert.view(size: 12).foregroundStyle(c.danger)
            default: OPIcon.symbol("stop.circle").view(size: 12).foregroundStyle(c.mutedForeground)
            }
        }
        .frame(width: 14, height: 14)
        .accessibilityLabel(StateWord.word(item.status.rawValue) ?? (item.status == "completed" ? "Complete" : item.status.rawValue))
    }
}

/// A sub-agent's own conversation: its prompt, its steps folded as in the parent, its result.
struct ChildCanvas: View {
    let item: SessionItem
    let children: [SessionItem]
    var task: SessionBackgroundTask?
    let model: SessionScreenModel
    var focusRequest: String? = nil
    var close: (@MainActor () -> Void)?
    @State private var open: Set<String> = []
    @State private var history: [ClaudeHistoryMessage] = []
    @State private var hasOlder = false
    @State private var loadingOlder = false
    @State private var historyError: String?
    @State private var focusedRequest: String?
    @Environment(\.op) private var c

    private var title: String { item.body["title"]?.stringValue ?? item.body["agentType"]?.stringValue ?? "Sub-agent" }

    private var agentId: String? { task?.id ?? item.body["agentId"]?.stringValue }

    /// Task-only Claude agents have no stream items; their transcript comes from the machine.
    private var readsTranscript: Bool {
        model.session?.harness == "claude" && model.session?.nativeId != nil && agentId != nil
            && item.body["childSessionId"]?.stringValue == nil && !children.contains { $0.type != "request" }
    }

    private var active: Bool {
        (item.status == "running" || task != nil) && item.body["activity"]?.stringValue != "idle"
    }

    var body: some View {
        Group {
            if let close {
                VStack(spacing: 0) {
                    HStack(spacing: 8) {
                        SubagentStatus(item: item)
                        Text(title).opFont(.footnoteStrong).foregroundStyle(c.foreground).lineLimit(1)
                        Spacer(minLength: 4)
                        if let task = task ?? model.session?.backgroundTasks.first(where: { $0.itemId == item.id }),
                           active, model.canSteer {
                            StopSquare(label: "Stop \(title)") { Task { await model.stopTask(task.id) } }
                        }
                        OPCloseButton(action: close)
                            .frame(width: OPSize.controlSmall, height: OPSize.controlSmall)
                    }
                    .padding(.horizontal, 12).padding(.vertical, 6)
                    .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
                    canvas
                }
            } else {
                canvas
                    .navigationTitle(title)
                    .navigationBarTitleDisplayMode(.inline)
            }
        }
        .task(id: [readsTranscript, active]) { await follow() }
        .environment(\.insideSubagent, true)
    }

    private var rows: [SessionItem] {
        guard readsTranscript else { return children }
        return (AgentTranscript.items(history, sessionId: model.sessionId) + children).enumerated()
            .sorted { ($0.element.startedAt, $0.offset) < ($1.element.startedAt, $1.offset) }
            .map(\.element)
    }

    private var canvas: some View {
        let rows = rows
        let prompt = item.body["prompt"]?.stringValue ?? ""
        let result = item.body["result"]?.stringValue ?? ""
        let showsPrompt = !prompt.isEmpty && !rows.contains { $0.type == "user_message" && $0.text("text") == prompt }
        let showsResult = !result.isEmpty && !rows.contains { $0.type == "assistant_message" && $0.text("text") == result }
        let conversation = Conversation(items: rows, requests: model.view.state.requests)
        return ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    if readsTranscript && hasOlder {
                        Button(loadingOlder ? "Loading…" : "Load older") { Task { await older() } }
                            .opStyle(.ghost, size: .small)
                            .frame(maxWidth: .infinity)
                            .disabled(loadingOlder)
                    }
                    if let historyError {
                        Text(historyError).opFont(.footnote).foregroundStyle(c.warning)
                    }
                    if showsPrompt {
                        Text(prompt).opFont(.prose).foregroundStyle(c.foreground)
                            .padding(.horizontal, 12).padding(.vertical, 6)
                            .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.md))
                            .frame(maxWidth: .infinity, alignment: .trailing)
                    }
                    ForEach(conversation.blocks) { block in
                        switch block {
                        case .item(let child): CanvasItemView(item: child, model: model, open: $open).id(child.id)
                        case .work(let items):
                            if model.quiet {
                                RunLine(items: items, working: false, model: model, open: $open)
                            } else {
                                VStack(alignment: .leading, spacing: 1) {
                                    ForEach(items, id: \.id) { CanvasItemView(item: $0, model: model, open: $open) }
                                }
                                .padding(.leading, 12)
                                .overlay(alignment: .leading) { Rectangle().fill(c.border).frame(width: 1) }
                                .padding(.leading, 5)
                            }
                        }
                    }
                    if showsResult {
                        MarkdownView(text: result)
                    }
                    if rows.isEmpty && !showsPrompt && !showsResult {
                        Text("Nothing here yet.").opFont(.footnote).foregroundStyle(c.faintForeground)
                            .frame(maxWidth: .infinity).padding(.vertical, OPSpace.block)
                    }
                }
                .padding(16)
            }
            .defaultScrollAnchor(.bottom, for: .initialOffset)
            .onChange(of: rows.map(\.id), initial: true) { revealRequest(proxy) }
            .onChange(of: focusRequest) { revealRequest(proxy) }
            .background(c.background)
            .safeAreaInset(edge: .bottom) {
                Text("Messaging a sub-agent directly isn't available on this machine yet.")
                    .opFont(.footnote).foregroundStyle(c.mutedForeground)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(16)
                    .background(c.background)
            }
        }
    }

    private func revealRequest(_ proxy: ScrollViewProxy) {
        guard let id = focusRequest, focusedRequest != id,
              let request = children.first(where: { $0.type == "request" && $0.body["requestId"]?.stringValue == id }) else { return }
        focusedRequest = id
        // A newly presented sheet must lay out its scroll content before seeking the request.
        DispatchQueue.main.async { proxy.scrollTo(request.id, anchor: .center) }
    }

    private func follow() async {
        guard readsTranscript, let agentId else { return }
        while !Task.isCancelled {
            do {
                let page = try await model.agentHistory(agentId: agentId, before: nil)
                (history, hasOlder) = AgentTranscript.merge(history, hasOlder: hasOlder, page: page)
                historyError = nil
            } catch is CancellationError {
                return
            } catch {
                historyError = SessionScreenModel.describe(error)
            }
            guard active, (try? await Task.sleep(for: .seconds(2))) != nil else { return }
        }
    }

    private func older() async {
        guard let agentId, let first = history.first?.uuid, !loadingOlder else { return }
        loadingOlder = true
        defer { loadingOlder = false }
        do {
            let page = try await model.agentHistory(agentId: agentId, before: first)
            (history, hasOlder) = AgentTranscript.merge(history, hasOlder: hasOlder, page: page)
            historyError = nil
        } catch {
            historyError = SessionScreenModel.describe(error)
        }
    }
}

/// Floats at the bottom of the conversation: how many sub-agents are working, and the background tasks.
struct AgentsPill: View {
    let work: SessionWork
    let action: (SideTab) -> Void
    @Environment(\.op) private var c

    var body: some View {
        if work.recent.isEmpty {
            if work.pillShown(at: .now) { pill(now: .now) }
        } else {
            TimelineView(.periodic(from: .now, by: 1)) { context in
                if work.pillShown(at: context.date) { pill(now: context.date) }
            }
        }
    }

    private func pill(now: Date) -> some View {
        let total = work.totalAgents
        let tasks = work.tasks
        let failure = work.failure(at: now)
        let showsTasks = failure != nil || !tasks.isEmpty
        return HStack(spacing: 0) {
            if total > 0 {
                half(.agents) {
                    HStack(spacing: 6) {
                        OPIcon.users.view(size: 14).foregroundStyle(work.working > 0 ? c.accent : c.mutedForeground)
                        Text("\(work.working > 0 ? work.working : total)").opFont(.monoSmall).monospacedDigit()
                    }
                }
                .accessibilityLabel("\(work.working) of \(total) sub-agents working")
            }
            if total > 0 && showsTasks { Rectangle().fill(c.border).frame(width: 1, height: 16) }
            if let failure {
                let agent = failure.task.kind == "subagent"
                let name = failure.task.title.isEmpty ? (agent ? "Sub-agent" : "Background task") : failure.task.title
                half(agent ? .agents : .jobs) {
                    HStack(spacing: 6) {
                        (agent ? OPIcon.users : OPIcon.squareTerminal).view(size: 14)
                        Text(agent ? name : Self.shortName(name)).lineLimit(1)
                        OPIcon.circleAlert.view(size: 12)
                    }
                    .foregroundStyle(c.danger)
                    .frame(maxWidth: 200)
                }
                .accessibilityLabel("\(name) failed")
            } else if tasks.count == 1 {
                half(.jobs) {
                    HStack(spacing: 6) {
                        OPIcon.squareTerminal.view(size: 14).foregroundStyle(c.info)
                        Text(Self.shortName(tasks[0].title)).lineLimit(1)
                        if let start = tasks[0].startedAt.flatMap(Timestamp.parse) {
                            TimelineView(.periodic(from: .now, by: 1)) { context in
                                Text(RunSummary.clock(context.date.timeIntervalSince(start) * 1000))
                                    .opFont(.monoSmall).monospacedDigit().foregroundStyle(c.foreground)
                            }
                        }
                    }
                    .frame(maxWidth: 200)
                }
                .accessibilityLabel("1 background task running")
            } else if showsTasks {
                half(.jobs) {
                    HStack(spacing: 6) {
                        OPIcon.squareTerminal.view(size: 14).foregroundStyle(tasks.isEmpty ? c.mutedForeground : c.info)
                        Text("\(tasks.count)").opFont(.monoSmall).monospacedDigit()
                    }
                }
                .accessibilityLabel("\(tasks.count) background \(tasks.count == 1 ? "task" : "tasks") running")
            }
        }
        .opFont(.caption)
        .fontWeight(.medium)
        .foregroundStyle(c.mutedForeground)
        .frame(height: 28)
        .fixedSize()
        .background(c.card, in: Capsule())
        .overlay(Capsule().stroke(c.border, lineWidth: 1))
        .opShadow(.lg)
    }

    private func half(_ tab: SideTab, @ViewBuilder _ label: () -> some View) -> some View {
        Button { action(tab) } label: {
            label().padding(.horizontal, 10).frame(maxHeight: .infinity).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isButton)
    }

    /// The command's first word, or two for npm, go and make ("npm run", "go test").
    static func shortName(_ command: String) -> String {
        let words = command.split(separator: " ")
        guard let first = words.first else { return command }
        if ["npm", "go", "make"].contains(String(first)), words.count > 1 { return "\(first) \(words[1])" }
        return String(first)
    }
}

/// The pill's sheet: Sub-agents and Background tasks, each with a count. A side pane panel shows only its own list.
struct AgentsSheet: View {
    let work: SessionWork
    let childrenOf: (SessionItem) -> [SessionItem]
    let model: SessionScreenModel
    var preview = false
    var panel: SideTab?
    @State private var tab: SideTab
    @State private var opened: OpenedTask?
    @Environment(\.op) private var c

    init(work: SessionWork, childrenOf: @escaping (SessionItem) -> [SessionItem], model: SessionScreenModel,
         preview: Bool = false, panel: SideTab? = nil, tab: SideTab = .agents) {
        self.work = work
        self.childrenOf = childrenOf
        self.model = model
        self.preview = preview
        self.panel = panel
        _tab = State(initialValue: tab)
    }

    private var shown: SideTab { panel ?? tab }

    var body: some View {
        if panel != nil {
            ScrollView { lists.padding(12) }
                .background(c.background)
                .sheet(item: $opened) { open in
                    NavigationStack { detail(open) }
                        .presentationDetents([.medium, .large])
                        .presentationDragIndicator(.visible)
                }
        } else {
            NavigationStack {
                ScrollView {
                    VStack(alignment: .leading, spacing: 8) {
                        Picker("", selection: $tab) {
                            Text("Sub-agents \(work.totalAgents)").tag(SideTab.agents)
                            Text("Background tasks \(work.tasks.count)").tag(SideTab.jobs)
                        }
                        .pickerStyle(.segmented)
                        .padding(.bottom, 8)
                        lists
                    }
                    .padding(16)
                }
                .background(c.background)
                .navigationTitle("Agents")
                .navigationBarTitleDisplayMode(.inline)
                .navigationDestination(item: $opened) { detail($0) }
            }
            .presentationDetents([.medium, .large])
            .presentationDragIndicator(.visible)
        }
    }

    private var lists: some View {
        VStack(alignment: .leading, spacing: 8) {
            if shown == .agents {
                if work.totalAgents == 0 { empty("No sub-agents in this session.") }
                ForEach(work.agents, id: \.id) { agent in
                    SubagentCard(item: agent, children: childrenOf(agent), task: work.task(for: agent), model: model, preview: preview)
                }
                if !work.recentAgents.isEmpty {
                    finishedHeader
                    ForEach(work.recentAgents, id: \.task.id) { ended in
                        SubagentCard(item: SessionWork.card(ended.task, ended: ended.at), children: [], task: nil,
                                     model: model, preview: preview)
                    }
                }
            } else {
                if work.tasks.isEmpty && work.recentTasks.isEmpty { empty("Nothing is running in the background.") }
                ForEach(work.tasks, id: \.id) { task in
                    TaskRow(task: task, model: model, preview: preview) { opened = OpenedTask(task: task, ended: nil) }
                }
                if !work.recentTasks.isEmpty {
                    finishedHeader
                    ForEach(work.recentTasks, id: \.task.id) { ended in
                        EndedTaskRow(ended: ended, outcome: work.outcome(ended.task)) { opened = OpenedTask(task: ended.task, ended: ended.at) }
                    }
                }
            }
        }
    }

    private func detail(_ open: OpenedTask) -> some View {
        TaskDetail(task: model.session?.backgroundTasks.first { $0.id == open.task.id } ?? open.task, model: model, ended: open.ended)
    }

    private var finishedHeader: some View {
        Text("Just finished").opFont(.overline).foregroundStyle(c.faintForeground)
            .padding(.top, 8)
            .accessibilityAddTraits(.isHeader)
    }

    private func empty(_ text: String) -> some View {
        Text(text).opFont(.footnote).foregroundStyle(c.mutedForeground).padding(.vertical, 24).frame(maxWidth: .infinity)
    }
}

private struct OpenedTask: Identifiable, Hashable {
    let task: SessionBackgroundTask
    let ended: Date?
    var id: String { task.id }
}

private struct EndedTaskRow: View {
    let ended: EndedTask
    let outcome: ItemStatus
    let open: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        let failed = outcome == .failed
        HStack(alignment: .center, spacing: 10) {
            Group {
                switch outcome {
                case .failed: OPIcon.circleAlert.view(size: 14).foregroundStyle(c.danger)
                case .completed: OPIcon.check.view(size: 14).foregroundStyle(c.mutedForeground)
                default: OPIcon.symbol("stop.circle").view(size: 14).foregroundStyle(c.mutedForeground)
                }
            }
            .frame(width: 14)
            .accessibilityLabel(failed ? "Failed" : outcome == .completed ? "Done" : StateWord.word(outcome.rawValue) ?? "Stopped")
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(ended.task.title).opFont(.monoCode).foregroundStyle(c.foreground).lineLimit(1)
                    Spacer(minLength: 0)
                    TimelineView(.periodic(from: .now, by: 1)) { context in
                        Text(RunSummary.clock(context.date.timeIntervalSince(ended.at) * 1000) + " ago")
                            .opFont(.monoSmall).monospacedDigit().foregroundStyle(c.faintForeground)
                    }
                }
                if let output = ended.task.output?.split(separator: "\n").last, !output.isEmpty {
                    Text(String(output)).opFont(.monoSmall).foregroundStyle(failed ? c.danger : c.faintForeground).lineLimit(1)
                }
            }
        }
        .padding(10)
        .opBorder(c.border, radius: OPRadius.md)
        .opacity(0.8)
        .contentShape(Rectangle())
        .onTapGesture(perform: open)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isButton)
        .accessibilityHint("Shows its output")
    }
}

private struct TaskRow: View {
    let task: SessionBackgroundTask
    let model: SessionScreenModel
    let preview: Bool
    let open: () -> Void
    @State private var stopping = false
    @Environment(\.op) private var c

    var body: some View {
        HStack(alignment: .center, spacing: 10) {
            OPIcon.squareTerminal.view(size: 14).foregroundStyle(c.info)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(task.title).opFont(.monoCode).foregroundStyle(c.foreground).lineLimit(1)
                    Spacer(minLength: 0)
                    if let start = task.startedAt.flatMap(Timestamp.parse) {
                        TimelineView(.periodic(from: .now, by: 1)) { context in
                            Text(RunSummary.clock(context.date.timeIntervalSince(start) * 1000))
                                .opFont(.monoSmall).monospacedDigit().foregroundStyle(c.mutedForeground)
                        }
                    }
                }
                if let output = task.output?.split(separator: "\n").last, !output.isEmpty {
                    Text(String(output)).opFont(.monoSmall).foregroundStyle(c.faintForeground).lineLimit(1)
                }
            }
            if (model.canSteer || preview), task.canStop ?? true {
                if stopping {
                    ProgressView().controlSize(.small).frame(width: 24, height: 24).accessibilityLabel("Stopping")
                } else {
                    StopSquare(label: "Stop \(task.title)") {
                        guard !preview else { return }
                        stopping = true
                        Task { await model.stopTask(task.id); stopping = false }
                    }
                }
            }
        }
        .padding(10)
        .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.md))
        .opBorder(c.border, radius: OPRadius.md)
        .contentShape(Rectangle())
        .onTapGesture(perform: open)
        .accessibilityAction(named: "Show output", open)
    }
}

struct StopSquare: View {
    let label: String
    let action: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        Button(action: action) {
            OPIcon.square.view(size: 10).foregroundStyle(c.danger)
                .frame(width: 24, height: 24)
                .overlay(RoundedRectangle(cornerRadius: OPRadius.md).strokeBorder(c.danger.opacity(0.45), lineWidth: 1))
                .contentShape(Rectangle().inset(by: -10))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
    }
}
