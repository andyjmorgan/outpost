import OutpostModel
import OutpostTransport
import SwiftUI

@MainActor final class SubagentOpener {
    let open: (String) -> Void
    init(_ open: @escaping (String) -> Void) { self.open = open }
}

extension EnvironmentValues {
    @Entry var openSubagent: SubagentOpener?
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
                            ToolStack(items: children, animated: item.status == "running")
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
            NavigationStack { ChildCanvas(item: item, children: children, model: model) }
                .presentationDragIndicator(.visible)
        }
    }

    private var title: String { item.body["title"]?.stringValue ?? item.body["agentType"]?.stringValue ?? "Sub-agent" }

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
    let model: SessionScreenModel
    var close: (@MainActor () -> Void)?
    @State private var open: Set<String> = []
    @Environment(\.op) private var c

    private var title: String { item.body["title"]?.stringValue ?? item.body["agentType"]?.stringValue ?? "Sub-agent" }

    var body: some View {
        if let close {
            VStack(spacing: 0) {
                HStack(spacing: 8) {
                    SubagentStatus(item: item)
                    Text(title).opFont(.footnoteStrong).foregroundStyle(c.foreground).lineLimit(1)
                    Spacer(minLength: 4)
                    if let task = model.session?.backgroundTasks.first(where: { $0.itemId == item.id }),
                       item.status == "running", model.canSteer {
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

    private var canvas: some View {
        let conversation = Conversation(items: children, requests: model.view.state.requests)
        return ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if let prompt = item.body["prompt"]?.stringValue, !prompt.isEmpty {
                    Text(prompt).opFont(.prose).foregroundStyle(c.foreground)
                        .padding(.horizontal, 12).padding(.vertical, 6)
                        .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.md))
                        .frame(maxWidth: .infinity, alignment: .trailing)
                }
                ForEach(conversation.blocks) { block in
                    switch block {
                    case .item(let child): CanvasItemView(item: child, model: model, open: $open)
                    case .work(let items): RunLine(items: items, working: false, model: model, open: $open)
                    }
                }
                if let result = item.body["result"]?.stringValue, !result.isEmpty {
                    MarkdownView(text: result)
                }
            }
            .padding(16)
        }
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

/// Floats at the bottom of the conversation: how many sub-agents are working, and the background tasks.
struct AgentsPill: View {
    let subagents: [SessionItem]
    let tasks: [SessionBackgroundTask]
    let action: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        let working = subagents.filter { $0.status == "running" || $0.status == "waiting" }.count
        Button(action: action) {
            HStack(spacing: 0) {
                if !subagents.isEmpty {
                    HStack(spacing: 6) {
                        OPIcon.users.view(size: 14).foregroundStyle(working > 0 ? c.accent : c.mutedForeground)
                        Text("\(working > 0 ? working : subagents.count)").opFont(.monoSmall).monospacedDigit()
                    }
                    .padding(.horizontal, 10)
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel("\(working) of \(subagents.count) sub-agents working")
                }
                if !subagents.isEmpty && !tasks.isEmpty { Rectangle().fill(c.border).frame(width: 1, height: 16) }
                if !tasks.isEmpty {
                    HStack(spacing: 6) {
                        OPIcon.squareTerminal.view(size: 14).foregroundStyle(c.info)
                        if tasks.count == 1 {
                            Text(Self.shortName(tasks[0].title)).lineLimit(1)
                            if let start = tasks[0].startedAt.flatMap(Timestamp.parse) {
                                TimelineView(.periodic(from: .now, by: 1)) { context in
                                    Text(RunSummary.clock(context.date.timeIntervalSince(start) * 1000))
                                        .opFont(.monoSmall).monospacedDigit().foregroundStyle(c.foreground)
                                }
                            }
                        } else {
                            Text("\(tasks.count)").opFont(.monoSmall).monospacedDigit()
                        }
                    }
                    .padding(.horizontal, 10)
                    .accessibilityElement(children: .ignore)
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
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
    }

    /// The command's first word, or two for npm, go and make ("npm run", "go test").
    static func shortName(_ command: String) -> String {
        let words = command.split(separator: " ")
        guard let first = words.first else { return command }
        if ["npm", "go", "make"].contains(String(first)), words.count > 1 { return "\(first) \(words[1])" }
        return String(first)
    }
}

/// The pill's sheet: Sub-agents and Background tasks, each with a count.
struct AgentsSheet: View {
    let subagents: [SessionItem]
    let tasks: [SessionBackgroundTask]
    let childrenOf: (SessionItem) -> [SessionItem]
    let model: SessionScreenModel
    var preview = false
    var inline = false
    @State private var tab = 0
    @Environment(\.op) private var c

    private var independent: [SessionBackgroundTask] {
        let linked = Set(subagents.map(\.id))
        return tasks.filter { task in task.itemId.map { !linked.contains($0) } ?? true }
    }

    var body: some View {
        if inline {
            VStack(spacing: 0) {
                HStack(spacing: 4) {
                    strip("Sub-agents", subagents.count, 0)
                    strip("Background tasks", independent.count, 1)
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 12)
                .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
                ScrollView { lists.padding(12) }
                    .background(c.background)
            }
        } else {
            NavigationStack {
                ScrollView {
                    VStack(alignment: .leading, spacing: 8) {
                        Picker("", selection: $tab) {
                            Text("Sub-agents \(subagents.count)").tag(0)
                            Text("Background tasks \(independent.count)").tag(1)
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
            }
            .presentationDetents([.medium, .large])
            .presentationDragIndicator(.visible)
        }
    }

    private var lists: some View {
        VStack(alignment: .leading, spacing: 8) {
            if tab == 0 {
                if subagents.isEmpty { empty("No sub-agents in this session.") }
                ForEach(subagents, id: \.id) { agent in
                    SubagentCard(item: agent, children: childrenOf(agent),
                                 task: tasks.first { $0.itemId == agent.id }, model: model, preview: preview)
                }
            } else {
                if independent.isEmpty { empty("No background tasks running.") }
                ForEach(independent, id: \.id) { TaskRow(task: $0, model: model, preview: preview) }
            }
        }
    }

    private func strip(_ label: String, _ count: Int, _ value: Int) -> some View {
        let on = tab == value
        return Button { tab = value } label: {
            HStack(spacing: 4) {
                Text(label).opFont(.caption).fontWeight(.medium)
                Text("\(count)").opFont(.monoMicro).monospacedDigit().foregroundStyle(c.faintForeground)
            }
            .foregroundStyle(on ? c.foreground : c.mutedForeground)
            .padding(.horizontal, 6)
            .frame(height: 34)
            .overlay(alignment: .bottom) { Rectangle().fill(on ? c.foreground : .clear).frame(height: 1) }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(label), \(count)")
        .accessibilityAddTraits(on ? .isSelected : [])
    }

    private func empty(_ text: String) -> some View {
        Text(text).opFont(.footnote).foregroundStyle(c.mutedForeground).padding(.vertical, 24).frame(maxWidth: .infinity)
    }
}

private struct TaskRow: View {
    let task: SessionBackgroundTask
    let model: SessionScreenModel
    let preview: Bool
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
            if model.canSteer || preview {
                StopSquare(label: "Stop \(task.title)") { if !preview { Task { await model.stopTask(task.id) } } }
            }
        }
        .padding(10)
        .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.md))
        .opBorder(c.border, radius: OPRadius.md)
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
