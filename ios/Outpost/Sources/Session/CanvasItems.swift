import OutpostModel
import OutpostTransport
import SafariServices
import SwiftUI

extension SessionItem {
    func text(_ key: String) -> String? { body[key]?.stringValue }
}

/// A session this phone can see, enough to draw the icon on a message it sent.
struct AgentSender: Equatable {
    var name: String
    var iconURL: URL?
    var iconColor: String?
    /// A named agent has its own mark. A plain session uses its harness.
    var named: Bool
    var harness: String

    var harnessAsset: String? {
        switch harness {
        case "claude": "HarnessClaude"
        case "codex": "HarnessCodex"
        case "antigravity": "HarnessGemini"
        case "grok": "HarnessGrok"
        case "opencode": "HarnessOpenCode"
        case "pi": "HarnessPi"
        default: nil
        }
    }
}

extension EnvironmentValues {
    @Entry var agentSenders: [String: AgentSender] = [:]
}

/// The sender's own mark. MCP keeps the protocol mark. An unknown sender is its initial.
private struct AgentSenderMark: View {
    let agent: AgentMessage
    @Environment(\.agentSenders) private var senders
    @Environment(\.op) private var c

    var body: some View {
        if agent.mcp {
            OPIcon.mcp.view(size: 16).foregroundStyle(c.mutedForeground)
        } else if let sender = agent.session.flatMap({ senders[$0] }), sender.named {
            OPAgentIcon(name: sender.name.isEmpty ? agent.title : sender.name, url: sender.iconURL, side: 16, iconColor: sender.iconColor)
        } else if let asset = agent.session.flatMap({ senders[$0] })?.harnessAsset {
            Image(asset).resizable().scaledToFit().frame(width: 16, height: 16).accessibilityHidden(true)
        } else {
            OPAgentIcon(name: agent.title, url: nil, side: 16)
        }
    }
}

/// One conversation item, dispatched by type. Anything this build doesn't know draws as the Unknown fallback.
struct CanvasItemView: View {
    let item: SessionItem
    let model: SessionScreenModel
    @Binding var open: Set<String>
    @Environment(\.op) private var c

    var body: some View {
        switch item.type {
        case "user_message": UserMessageView(item: item, model: model)
        case "assistant_message": AssistantMessageView(item: item, model: model)
        case "reasoning":
            let text = item.text("text") ?? ""
            StepRow(item: item, icon: .icon(.brain), label: item.status == "running" ? "Thinking" : "Thought",
                    summary: StepText.firstLine(text), mono: false, open: $open, showsLabel: false,
                    hasDetail: !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) {
                ProseText(text: text)
            }
        case "command":
            let output = item.text("output") ?? ""
            if let git = GitActivity.read(command: item.text("command") ?? "", output: output, status: item.status.rawValue) {
                GitCards(item: item, activities: git, open: $open, onCommit: model.opensCommits ? { model.commit = $0 } : nil)
            } else {
                CommandStepView(item: item, open: $open)
            }
        case "file_change":
            FileChangeStepView(item: item, open: $open)
        case "web_search":
            let results: [JSONValue] = if case .array(let a)? = item.body["results"] { a } else { [] }
            StepRow(item: item, icon: .icon(.globe), label: "Searched", summary: item.text("query") ?? "", mono: false, open: $open,
                    hasDetail: !results.isEmpty) {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(Array(results.enumerated()), id: \.offset) { _, result in
                        SearchResultRow(title: result["title"]?.stringValue, url: result["url"]?.stringValue)
                    }
                }
            }
        case "tool":
            if let note = OperatorNote.read(item) {
                OperatorNoteView(note: note)
            } else if let asked = AskedQuestion.read(item) {
                AskedQuestionView(asked: asked)
            } else {
                ToolStepView(item: item, serverIcons: serverIcons, open: $open)
            }
        case "image_generation":
            GeneratedImageView(item: item, open: $open)
        case "plan":
            PlanStepView(item: item, open: $open)
        case "request":
            RequestItemView(item: item, model: model)
        case "notice":
            NoticeView(item: item)
        case "compaction":
            CompactionView(item: item)
        case "goal":
            GoalStepView(item: item, open: $open)
        case "goal_end":
            GoalEndView(item: item)
        case "conversation_reset":
            ResetView(item: item)
        case "model_switch":
            ModelSwitchView(item: item)
        case "link": LoginLinkCard(item: item, model: model)
        case "subagent":
            SubagentCard(item: item, children: model.view.state.items.filter { $0.parentItemId == item.id },
                         task: model.session?.backgroundTasks.first { $0.itemId == item.id || $0.id == item.text("agentId") },
                         model: model)
        case "unknown":
            let sample = StepText.shown(item.body["sample"])
            UnknownView(what: StepText.unknownWhat(where: item.text("where") ?? "", count: item.body["count"]),
                        text: PrettyJSON.reindent(sample) ?? sample)
        default:
            UnknownView(what: "item type \"\(item.type)\"", text: Self.whole(item))
        }
    }

    private var serverIcons: [String: ServerIcon] {
        guard item.type == "tool", item.text("server") != nil, ToolIcons.picture(item) == nil else { return [:] }
        return ToolIcons.serverIcons(model.view.state.items)
    }

    static func whole(_ item: SessionItem) -> String {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.withoutEscapingSlashes]
        guard let data = try? encoder.encode(item) else { return "" }
        let text = String(decoding: data, as: UTF8.self)
        return PrettyJSON.reindent(text) ?? text
    }
}

struct CommandStepView: View {
    let item: SessionItem
    @Binding var open: Set<String>
    @Environment(\.op) private var c

    var body: some View {
        let command = item.text("command") ?? ""
        let output = item.text("output") ?? ""
        let described = StepText.firstLine(item.text("description") ?? "")
        StepRow(item: item, icon: StepGlyph.of(item) ?? .icon(.squareTerminal),
                label: item.body["background"] == .bool(true) ? "Background command" : "Command",
                summary: described.isEmpty ? StepText.firstLine(command) : described, mono: described.isEmpty, open: $open,
                copies: [("Copy command", command)] + (output.isEmpty ? [] : [("Copy output", TerminalText.clean(output))])) {
            CodeBlock(text: command, prompt: true, copyLabel: "Copy command")
            if let description = item.text("description"), !description.isEmpty {
                Text(verbatim: description).opFont(.footnote).foregroundStyle(c.mutedForeground)
            }
            if !output.isEmpty {
                CodeBlock(text: TerminalText.clean(output), copyLabel: "Copy output", shares: true)
            } else if item.status != "running" {
                NoOutput()
            }
            if let line = StepText.exitLine(exitCode: item.body["exitCode"]?.intValue,
                                            truncated: item.body["outputTruncated"] == .bool(true)) {
                Text(line).opFont(.footnote).foregroundStyle(c.mutedForeground)
            }
        }
    }
}

struct FileChangeStepView: View {
    let item: SessionItem
    @Binding var open: Set<String>
    @Environment(\.op) private var c

    var body: some View {
        let step = FileChangeStep(item.body)
        let status = item.status.rawValue
        StepRow(item: item, icon: .icon(.filePen), label: step.label, summary: step.summary, mono: true, open: $open,
                hasDetail: step.hasDetail(status: status),
                copies: step.changes.count == 1 ? [("Copy path", step.changes[0].path)] : []) {
            if step.showsChanges(status: status) {
                ForEach(Array(step.changes.enumerated()), id: \.offset) { _, change in
                    if step.changes.count > 1 {
                        (Text(change.label).font(Font(OPFont.footnoteStrong.uiFont())).foregroundColor(c.mutedForeground)
                         + Text(verbatim: "  " + change.path).foregroundColor(c.foreground))
                            .opFont(.mono).lineLimit(1).truncationMode(.middle)
                    }
                    if !change.diff.isEmpty {
                        StepDiff(text: change.diff.hasSuffix("\n") ? String(change.diff.dropLast()) : change.diff)
                    } else if status == "completed" {
                        Text("No diff was recorded.").opFont(.footnote).foregroundStyle(c.faintForeground)
                    }
                }
            }
            if let error = step.error {
                Text(verbatim: error).opFont(.footnote).foregroundStyle(c.danger).textSelection(.enabled)
            }
        }
    }
}

/// A question_ask call as the question it filed: its title on its own rule, never the JSON.
struct AskedQuestionView: View {
    let asked: AskedQuestion
    @Environment(\.op) private var c

    var body: some View {
        let tone = asked.failed ? c.danger : asked.running ? c.foreground : c.mutedForeground
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 8) {
                OPIcon.symbol("questionmark.bubble").view(size: 14).foregroundStyle(asked.running ? c.faintForeground : tone)
                Text(asked.label).opFont(.footnoteMedium).foregroundStyle(tone)
            }
            if !asked.title.isEmpty {
                Text(verbatim: asked.title).opFont(.prose).foregroundStyle(c.foreground)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            if !asked.detail.isEmpty, !asked.failed {
                Text(verbatim: asked.detail).opFont(.footnote).foregroundStyle(c.mutedForeground)
            }
            if !asked.reason.isEmpty {
                Text(verbatim: asked.reason).opFont(.footnote).foregroundStyle(c.danger).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .padding(.leading, 12)
        .overlay(alignment: .leading) { Rectangle().fill(c.border).frame(width: 1) }
        .padding(.leading, 5)
        .accessibilityElement(children: .combine)
    }
}

/// What a question's asker was told when it was closed: who closed it, the choice and the person's words. What the
/// machine wrote for the agent stays folded under it.
struct QuestionOutcomeBubble: View {
    let outcome: QuestionOutcome
    let item: SessionItem
    let model: SessionScreenModel
    @State private var open = false
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .trailing, spacing: 4) {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    if outcome.via.isEmpty {
                        Image(systemName: "person").font(.system(size: 12)).foregroundStyle(c.mutedForeground)
                    } else {
                        OPIcon.symbol("sparkles").view(size: 12).foregroundStyle(c.mutedForeground)
                    }
                    Text(outcome.via.isEmpty ? "You" : outcome.via).opFont(.footnoteMedium).foregroundStyle(c.foreground).lineLimit(1)
                    Text(outcome.verb).opFont(.footnote).foregroundStyle(c.mutedForeground)
                }
                if !outcome.title.isEmpty {
                    Text(verbatim: outcome.title).opFont(.footnote).foregroundStyle(c.mutedForeground)
                }
                if !outcome.option.isEmpty { chosen(outcome.option) }
                ForEach(Array(outcome.parts.enumerated()), id: \.offset) { _, part in
                    VStack(alignment: .leading, spacing: 1) {
                        Text(verbatim: part.header).opFont(.caption).foregroundStyle(c.mutedForeground)
                        if part.chosen { chosen(part.answer) } else {
                            Text(verbatim: part.answer).opFont(.callout).foregroundStyle(c.foreground)
                        }
                    }
                }
                if !outcome.note.isEmpty {
                    Text(verbatim: outcome.note).opFont(.prose).foregroundStyle(c.foreground).textSelection(.enabled)
                }
                if !outcome.received.isEmpty {
                    Button { withAnimation(.snappy) { open.toggle() } } label: {
                        HStack(spacing: 4) {
                            Image(systemName: "chevron.right").font(.system(size: 9, weight: .semibold))
                                .rotationEffect(.degrees(open ? 90 : 0))
                            Text("What the agent received").opFont(.caption)
                        }
                        .foregroundStyle(c.mutedForeground)
                        .frame(minHeight: 28)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(open ? [.isSelected] : [])
                    if open {
                        Text(verbatim: outcome.received).opFont(.caption).foregroundStyle(c.mutedForeground).textSelection(.enabled)
                    }
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.md))
            .opBorder(c.border, radius: OPRadius.md)
            .containerRelativeFrame(.horizontal, alignment: .trailing) { width, _ in width * 0.85 }
            MessageMeta(item: item, model: model, copyText: outcome.received)
        }
        .frame(maxWidth: .infinity, alignment: .trailing)
    }

    private func chosen(_ label: String) -> some View {
        HStack(spacing: 5) {
            Image(systemName: "checkmark").font(.system(size: 11, weight: .semibold)).foregroundStyle(c.success)
            Text(verbatim: label).opFont(.calloutMedium).foregroundStyle(c.foreground)
        }
    }
}

/// A notify_operator call as the note it sent: the message, on its own rule, never the JSON.
struct OperatorNoteView: View {
    let note: OperatorNote
    @Environment(\.op) private var c

    private var steer: Bool { note.kind == "steer" && !note.failed && !note.running }

    private var headerColor: Color {
        if note.failed { return c.danger }
        if note.running { return c.foreground }
        return steer ? c.warning : c.info
    }

    private var copyText: String {
        [note.message, note.reason].filter { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }.joined(separator: "\n")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 8) {
                if steer {
                    Circle().fill(c.warning).frame(width: OPSize.dot, height: OPSize.dot).accessibilityHidden(true)
                } else {
                    OPIcon.symbol("bell").view(size: 14).foregroundStyle(note.running ? c.faintForeground : headerColor)
                }
                Text(note.label).opFont(.footnoteMedium).foregroundStyle(headerColor)
            }
            if !note.message.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Text(verbatim: note.message).opFont(.prose).foregroundStyle(c.foreground)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            if !note.reason.isEmpty {
                Text(verbatim: note.reason).opFont(.footnote).foregroundStyle(c.danger)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .padding(.leading, 12)
        .overlay(alignment: .leading) { Rectangle().fill(c.border).frame(width: 1) }
        .padding(.leading, 5)
        .accessibilityElement(children: .combine)
        .contextMenu {
            if !copyText.isEmpty {
                Button("Copy", systemImage: "doc.on.doc") { UIPasteboard.general.string = copyText }
            }
        }
    }
}

struct ToolStepView: View {
    let item: SessionItem
    let serverIcons: [String: ServerIcon]
    @Binding var open: Set<String>
    @Environment(\.op) private var c

    var body: some View {
        let input = item.body["input"] ?? .null
        let hasInput = if case .object(let o) = input { !o.isEmpty } else { false }
        let inputText = hasInput ? PrettyJSON.print(input) : ""
        let output = StepText.shown(item.body["output"])
        StepRow(item: item, icon: StepGlyph.of(item, serverIcons: serverIcons) ?? .icon(.wrench),
                label: StepText.toolLabel(name: item.text("name") ?? "", server: item.text("server")),
                summary: StepText.toolHint(input), mono: true, open: $open,
                hasDetail: hasInput || !output.isEmpty || item.status != "running",
                copies: (hasInput ? [("Copy input", inputText)] : []) + (output.isEmpty ? [] : [("Copy output", output)])) {
            if hasInput { CodeBlock(text: inputText, copyLabel: "Copy input") }
            if !output.isEmpty {
                CodeBlock(text: output, tint: item.body["isError"] == .bool(true) && item.status != "blocked" ? c.danger : nil, copyLabel: "Copy output", shares: true)
            } else if item.status != "running" {
                NoOutput()
            }
        }
    }
}

struct PlanStepView: View {
    let item: SessionItem
    @Binding var open: Set<String>
    @Environment(\.op) private var c

    var body: some View {
        let steps = PlanStep.steps(item.body)
        StepRow(item: item, icon: .icon(.listChecks), label: "Plan", summary: PlanStep.summary(steps), mono: false, open: $open,
                startsOpen: true) {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(Array(steps.enumerated()), id: \.offset) { _, step in
                    HStack(alignment: .top, spacing: 8) {
                        mark(step.state).view(size: 14).frame(width: 16, height: 16)
                            .foregroundStyle(step.state == .done ? c.success : step.state == .inProgress ? c.accent : c.faintForeground)
                            .padding(.top, 2)
                            .animation(.easeInOut(duration: 0.2), value: step.state)
                        Text(verbatim: step.text).opFont(.body)
                            .foregroundStyle(step.state == .done ? c.mutedForeground : c.foreground)
                            .strikethrough(step.state == .done, color: c.borderStrong)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel("\(word(step.state)), \(step.text)")
                }
            }
        }
    }

    private func mark(_ state: PlanStep.State) -> OPIcon {
        switch state {
        case .done: .check
        case .inProgress: .circleDot
        case .toDo: .circleDashed
        }
    }

    private func word(_ state: PlanStep.State) -> String {
        switch state {
        case .done: "Done"
        case .inProgress: "In progress"
        case .toDo: "To do"
        }
    }
}

struct NoOutput: View {
    @Environment(\.op) private var c

    var body: some View { Text("No output.").opFont(.footnote).foregroundStyle(c.faintForeground) }
}

func compactJSON(_ value: JSONValue) -> String {
    let encoder = JSONEncoder()
    encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
    return (try? String(decoding: encoder.encode(value), as: UTF8.self)) ?? ""
}

// MARK: - Messages

struct UserMessageView: View {
    let item: SessionItem
    let model: SessionScreenModel
    @Environment(\.op) private var c

    private var canManageQueued: Bool {
        model.canSteer && model.followUp == "queue" && model.view.state.turns[item.turnId]?.status == "queued"
    }

    @ViewBuilder private var queuedActions: some View {
        let busy = model.queuedBusy.contains(item.id)
        Button("Send now") { Task { await model.sendNow(item.id) } }.disabled(busy)
        Button("Remove", role: .destructive) { Task { await model.removeQueued(item.id) } }.disabled(busy)
    }

    var body: some View {
        if let outcome = QuestionOutcome.read(item.body) {
            QuestionOutcomeBubble(outcome: outcome, item: item, model: model)
        } else if let handover = Handover.parse(item.text("text") ?? "") {
            handoverRow(handover)
        } else if let agent = AgentMessage.parse(item.text("text") ?? "") {
            agentRow(agent)
        } else if let wake = WakeMessage.parse(item.text("text") ?? "") {
            incomingRow(text: wake.body, spoken: "Wake from Outpost: \(wake.body)") {
                OPIcon.clock3.view(size: 16).foregroundStyle(c.mutedForeground).accessibilityHidden(true)
                Text("Outpost").opFont(.footnoteMedium).foregroundStyle(c.foreground)
                Text("Wake").opFont(.footnote).foregroundStyle(c.mutedForeground)
            }
        } else {
            personRow
        }
    }

    /// A session_send block on the incoming side, named so it is not the person.
    @ViewBuilder private func agentRow(_ agent: AgentMessage) -> some View {
        incomingRow(text: agent.body, spoken: "Message from \(agent.title)\(agent.reply ? ", reply" : ""): \(agent.body)") {
            AgentSenderMark(agent: agent)
            Text(agent.title).opFont(.footnoteMedium).foregroundStyle(c.foreground).lineLimit(1)
            if agent.mcp, let from = agent.from, !from.isEmpty {
                Text("MCP").opFont(.footnote).foregroundStyle(c.mutedForeground)
            }
            if !agent.mcp, let machine = agent.machine, !machine.isEmpty {
                Text(verbatim: machine)
                    .opFont(.mono)
                    .foregroundStyle(c.mutedForeground)
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
            }
            if agent.reply { OPStatusPill(tone: .info, label: "Reply") }
        }
    }

    /// A question the person handed this agent: their own words, then what the asking agent wrote, quoted under its name
    /// and machine so it never reads as the person's (#512).
    @ViewBuilder private func handoverRow(_ h: Handover) -> some View {
        incomingRow(text: h.note, spoken: "You handed over a question. \(h.from) on \(h.machine) asked: \(h.title)") {
            Image(systemName: "person").font(.system(size: 12)).foregroundStyle(c.mutedForeground).accessibilityHidden(true)
            Text("You").opFont(.footnoteMedium).foregroundStyle(c.foreground)
            Text("handed over a question").opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1)
        } footer: {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 8) {
                    OPAgentIcon(name: h.from.isEmpty ? "Agent" : h.from, url: nil, side: 16)
                    Text(verbatim: h.from.isEmpty ? "Agent" : h.from).opFont(.footnoteMedium).foregroundStyle(c.foreground).lineLimit(1)
                    if !h.machine.isEmpty {
                        Text(verbatim: h.machine).opFont(.mono).foregroundStyle(c.mutedForeground).lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                    }
                    Text("asked").opFont(.footnote).foregroundStyle(c.mutedForeground)
                }
                Text(verbatim: h.title).opFont(.prose).foregroundStyle(c.mutedForeground).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.leading, 12)
            .overlay(alignment: .leading) { Rectangle().fill(c.border).frame(width: 1) }
            .padding(.top, 6)
        }
    }

    /// Agent messages and Outpost wakes share their layout and message actions.
    @ViewBuilder private func incomingRow<Header: View>(text: String, spoken: String, @ViewBuilder header: () -> Header) -> some View {
        incomingRow(text: text, spoken: spoken, header: header) { EmptyView() }
    }

    @ViewBuilder private func incomingRow<Header: View, Footer: View>(text: String, spoken: String, @ViewBuilder header: () -> Header,
                                                                     @ViewBuilder footer: () -> Footer) -> some View {
        let queued = model.view.state.turns[item.turnId]?.status == "queued"
        VStack(alignment: .trailing, spacing: 4) {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 8) {
                    header()
                }
                if !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    Text(verbatim: text)
                        .opFont(.prose)
                        .foregroundStyle(c.foreground)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.top, 2)
                }
                footer()
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.md))
            .opBorder(c.border, radius: OPRadius.md)
            .containerRelativeFrame(.horizontal, alignment: .trailing) { width, _ in width * 0.85 }
            HStack(spacing: 8) {
                if queued { Text("Queued").opFont(.caption2).foregroundStyle(c.faintForeground) }
                if canManageQueued {
                    Menu { queuedActions } label: {
                        Image(systemName: "ellipsis").font(.system(size: 11)).foregroundStyle(c.faintForeground)
                            .frame(width: 16, height: 16)
                            .contentShape(Rectangle().inset(by: -14))
                    }
                    .menuActionDismissBehavior(.automatic)
                    .accessibilityLabel("Queued message actions")
                }
                MessageMeta(item: item, model: model, copyText: text)
            }
        }
        .frame(maxWidth: .infinity, alignment: .trailing)
        .contextMenu {
            if canManageQueued { queuedActions }
            Button("Copy", systemImage: "doc.on.doc") { UIPasteboard.general.string = text }
            ShareLink(item: text)
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(queued ? "Queued \(spoken)" : spoken)
        .accessibilityActions {
            if canManageQueued {
                Button("Send now") { Task { await model.sendNow(item.id) } }
                Button("Remove") { Task { await model.removeQueued(item.id) } }
            }
        }
    }

    @ViewBuilder private var personRow: some View {
        let queued = model.view.state.turns[item.turnId]?.status == "queued"
        VStack(alignment: .trailing, spacing: 4) {
            if case .array(let images)? = item.body["images"], !images.isEmpty {
                HStack(spacing: 6) {
                    ForEach(Array(images.compactMap(\.stringValue).enumerated()), id: \.offset) { _, path in
                        MachineImage(path: path)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .trailing)
            }
            if !(item.text("text") ?? "").isEmpty {
            Text(verbatim: item.text("text") ?? "")
                .opFont(.prose)
                .foregroundStyle(c.foreground)
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.md))
                .opBorder(c.border, radius: OPRadius.md)
                .textSelection(.enabled)
                .containerRelativeFrame(.horizontal, alignment: .trailing) { width, _ in width * 0.85 }
                .frame(maxWidth: .infinity, alignment: .trailing)
                .contextMenu {
                    if canManageQueued { queuedActions }
                    Button("Copy", systemImage: "doc.on.doc") { UIPasteboard.general.string = item.text("text") }
                    ShareLink(item: item.text("text") ?? "")
                }
            }
            HStack(spacing: 8) {
                if queued { Text("Queued").opFont(.caption2).foregroundStyle(c.faintForeground) }
                if canManageQueued {
                    Menu { queuedActions } label: {
                        Image(systemName: "ellipsis").font(.system(size: 11)).foregroundStyle(c.faintForeground)
                            .frame(width: 16, height: 16)
                            .contentShape(Rectangle().inset(by: -14))
                    }
                    .menuActionDismissBehavior(.automatic)
                    .accessibilityLabel("Queued message actions")
                }
                MessageMeta(item: item, model: model)
            }
        }
        .frame(maxWidth: .infinity, alignment: .trailing)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(queued ? "Queued message: \(item.text("text") ?? "")" : "You said: \(item.text("text") ?? "")")
        .accessibilityActions {
            if canManageQueued {
                Button("Send now") { Task { await model.sendNow(item.id) } }
                Button("Remove") { Task { await model.removeQueued(item.id) } }
            }
        }
    }
}

/// Suggested answers a reply ends with (Codex's `questions` on a final message). Options come as plain strings or
/// as `{label}`; a title may be `title`, `question` or `header`. Answering is just sending the option as the next message.
struct ReplyChoices: Equatable {
    var title: String
    var options: [String]

    static func of(_ item: SessionItem) -> [ReplyChoices] {
        guard case .array(let list)? = item.body["questions"] else { return [] }
        return list.compactMap { entry in
            guard case .object(let q) = entry, case .array(let raw)? = q["options"] else { return nil }
            let options = raw.compactMap { option -> String? in
                if let text = option.stringValue { return text }
                if case .object(let o) = option { return o["label"]?.stringValue }
                return nil
            }.filter { !$0.isEmpty }
            guard !options.isEmpty else { return nil }
            let title = q["title"]?.stringValue ?? q["question"]?.stringValue ?? q["header"]?.stringValue ?? ""
            return ReplyChoices(title: title, options: options)
        }
    }
}

private struct ReplyChoicesView: View {
    let choice: ReplyChoices
    let send: (String) -> Void
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            ForEach(choice.options, id: \.self) { option in
                Button { send(option) } label: {
                    HStack(spacing: 8) {
                        Text(option).opFont(.footnote).foregroundStyle(c.foreground)
                            .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                        Spacer(minLength: 8)
                        OPIcon.symbol("arrow.up").view(size: 11).foregroundStyle(c.faintForeground)
                    }
                    .padding(.horizontal, 10).padding(.vertical, 8)
                    .frame(minHeight: 36)
                    .opBorder(c.border, radius: OPRadius.sm)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .hoverEffect(.highlight)
                .accessibilityLabel("Answer: \(option)")
            }
        }
        .padding(.top, 6)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(choice.title)
    }
}

struct AssistantMessageView: View {
    let item: SessionItem
    let model: SessionScreenModel
    @State private var selecting = false
    @State private var forking = false
    @Environment(\.op) private var c

    private var canFork: Bool {
        item.status != "running" && model.canSteer && ForkPoints.of(model.view.state).contains(item.id)
    }

    private var plain: String {
        let text = item.text("text") ?? ""
        let options = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace)
        return (try? AttributedString(markdown: text, options: options)).map { String($0.characters) } ?? text
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            MarkdownView(text: item.text("text") ?? "", streaming: item.status == "running")
            if item.status == "running" {
                RoundedRectangle(cornerRadius: 1).fill(c.accent).frame(width: 6, height: 14).pulsing()
            } else if item.status == "interrupted" {
                Text("Stopped before it finished.").opFont(.footnote).foregroundStyle(c.mutedForeground)
            }
            if item.status == "completed", model.canSteer, model.view.state.items.last?.id == item.id {
                ForEach(Array(ReplyChoices.of(item).enumerated()), id: \.offset) { _, choice in
                    ReplyChoicesView(choice: choice) { text in Task { await model.reply(text) } }
                        .disabled(model.sending)
                }
            }
            if item.status != "running" {
                MessageMeta(item: item, model: model, onFork: canFork ? { forking = true } : nil)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .contextMenu {
            Button("Copy", systemImage: "doc.on.doc") { UIPasteboard.general.string = item.text("text") }
            Button("Copy as plain text", systemImage: "doc.plaintext") { UIPasteboard.general.string = plain }
            ShareLink(item: item.text("text") ?? "")
            Button("Select Text", systemImage: "selection.pin.in.out") { selecting = true }
            if canFork {
                Button("Fork from here", systemImage: "arrow.triangle.branch") { forking = true }
            }
        }
        .sheet(isPresented: $selecting) { SelectTextSheet(text: plain) }
        .sheet(isPresented: $forking) { ForkSheet(item: item, model: model) }
    }
}

/// The whole reply in one selectable view: SwiftUI can't select across the reply's separate blocks.
struct SelectTextSheet: View {
    let text: String
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    var body: some View {
        NavigationStack {
            SelectableText(text: text, color: UIColor(c.foreground))
                .background(c.background)
                .navigationTitle("Select Text")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar { ToolbarItem(placement: .confirmationAction) { OPCloseButton() } }
        }
        .presentationDetents([.medium, .large])
    }
}

private struct SelectableText: UIViewRepresentable {
    let text: String
    let color: UIColor

    func makeUIView(context: Context) -> UITextView {
        let view = UITextView()
        view.isEditable = false
        view.isSelectable = true
        view.backgroundColor = .clear
        view.textContainerInset = UIEdgeInsets(top: 16, left: 12, bottom: 16, right: 12)
        view.adjustsFontForContentSizeCategory = true
        return view
    }

    func updateUIView(_ view: UITextView, context: Context) {
        view.font = OPFont.prose.uiFont(for: view.traitCollection)
        view.textColor = color
        if view.text != text { view.text = text }
    }
}

struct ProseText: View {
    let text: String

    var body: some View { MarkdownView(text: text) }
}

// MARK: - Step row

/// A step is a row, not a card: icon, label, one-line summary, state, and a chevron when there is detail.
struct StepRow<Detail: View>: View {
    let item: SessionItem
    let icon: StepGlyph
    let label: String
    let summary: String
    let mono: Bool
    @Binding var open: Set<String>
    var startsOpen = false
    var showsLabel = true
    var hasDetail = true
    var copies: [(String, String)] = []
    /// A state of the step's own, for one the item's status does not say (a goal's): a dot and a word.
    var state: (tone: StatusTone, label: String)?
    @ViewBuilder var detail: Detail
    @Environment(\.op) private var c

    var body: some View {
        // A refused call reads like a failed one; the word at the end says which it was.
        let failed = state == nil && (item.status == "failed" || item.status == "blocked")
        let expanded = hasDetail && open.contains(item.id) != startsOpen
        VStack(alignment: .leading, spacing: 0) {
            Button {
                guard hasDetail else { return }
                withAnimation(.easeInOut(duration: 0.15)) {
                    if open.contains(item.id) { open.remove(item.id) } else { open.insert(item.id) }
                }
            } label: {
                HStack(spacing: 8) {
                    StepGlyphView(glyph: icon, size: 14, tint: failed && icon.tints ? c.danger : c.faintForeground)
                    if showsLabel {
                        Text(label).opFont(.footnoteMedium).foregroundStyle(failed ? c.danger : c.foreground)
                            .lineLimit(1).layoutPriority(1)
                    }
                    Text(verbatim: summary).opFont(mono ? .monoCode : .footnote).foregroundStyle(c.mutedForeground)
                        .lineLimit(1).truncationMode(.tail)
                    if let state {
                        OPStatusPill(tone: OutpostTone(state.tone), label: state.label, medium: state.tone == .muted)
                    } else {
                        StateWord(status: item.status.rawValue)
                    }
                    if hasDetail {
                        OPIcon.chevronRight.view(size: 12).foregroundStyle(c.faintForeground)
                            .rotationEffect(.degrees(expanded ? 90 : 0))
                    }
                    Spacer(minLength: 0)
                }
                .padding(.vertical, 4)
                .padding(.horizontal, 6)
                .frame(minHeight: 24)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .padding(.horizontal, -6)
            .modifier(CopyMenu(copies: copies))
            .accessibilityLabel([label, summary, state?.label ?? StateWord.word(item.status.rawValue)].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", "))
            .accessibilityValue(hasDetail ? (expanded ? "expanded" : "collapsed") : "")
            .accessibilityRemoveTraits(hasDetail ? [] : .isButton)
            if expanded {
                VStack(alignment: .leading, spacing: 6) { detail }
                    .padding(.leading, 12)
                    .overlay(alignment: .leading) { Rectangle().fill(c.border).frame(width: 1) }
                    .padding(.top, 4)
                    .padding(.leading, 6)
                    .padding(.bottom, 6)
                    .transition(.opacity)
            }
        }
    }
}

private struct CopyMenu: ViewModifier {
    let copies: [(String, String)]

    func body(content: Content) -> some View {
        if copies.isEmpty {
            content
        } else {
            content.contextMenu {
                ForEach(Array(copies.enumerated()), id: \.offset) { _, copy in
                    Button(copy.0, systemImage: "doc.on.doc") { UIPasteboard.general.string = copy.1 }
                }
            }
        }
    }
}

struct StateWord: View {
    let status: String
    @Environment(\.op) private var c
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.accessibilityDifferentiateWithoutColor) private var withoutColor
    @State private var spin = false

    static func word(_ status: String) -> String? {
        switch status {
        case "running": "Running"
        case "waiting": "Waiting"
        case "failed": "Failed"
        case "interrupted": "Stopped"
        case "declined": "Denied"
        case "blocked": "Blocked"
        default: nil
        }
    }

    var body: some View {
        switch status {
        case "running":
            Circle().trim(from: 0, to: 0.75).stroke(c.mutedForeground, style: StrokeStyle(lineWidth: 1.17, lineCap: .round))
                .frame(width: 12, height: 12)
                .rotationEffect(.degrees(spin ? 360 : 0))
                .onAppear { if !reduceMotion { withAnimation(OPMotion.spin) { spin = true } } }
                .accessibilityLabel("Running")
        case "failed" where !withoutColor:
            EmptyView()
        case "waiting", "failed", "interrupted", "declined", "blocked":
            Text(Self.word(status) ?? "").opFont(.footnoteStrong)
                .foregroundStyle(status == "waiting" ? c.warning : status == "failed" || status == "blocked" ? c.danger : c.mutedForeground)
        default:
            EmptyView()
        }
    }
}

struct CodeBlock: View {
    let text: String
    var prompt = false
    var tint: Color?
    var copyLabel = "Copy"
    var shares = false
    var reading: Binding<ReadState>? = nil
    @Environment(\.op) private var c

    var body: some View {
        ScrollView(.vertical) {
            (prompt ? Text("$ ").foregroundColor(c.faintForeground) + Text(verbatim: text) : Text(verbatim: text))
                .opFont(.monoCode).foregroundStyle(tint ?? c.codeForeground)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.vertical, 8).padding(.horizontal, 10)
                .readsContent(reading)
        }
        .frame(maxHeight: 320)
        .fixedSize(horizontal: false, vertical: true)
        .tracksReading(reading)
        .background(c.code, in: RoundedRectangle(cornerRadius: OPRadius.sm))
        .contextMenu {
            Button(copyLabel, systemImage: "doc.on.doc") { UIPasteboard.general.string = text }
            if shares { ShareLink(item: text) }
        }
    }
}

/// A unified diff, line by line: added and removed lines tinted, hunk headers in blue, long lines wrapped.
struct StepDiff: View {
    let text: String
    @Environment(\.op) private var c

    var body: some View {
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false)
        ScrollView(.vertical) {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                    let (fg, bg) = colours(line)
                    Text(verbatim: line.isEmpty ? " " : String(line))
                        .opFont(.monoCode).foregroundStyle(fg)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.horizontal, 10)
                        .background(bg)
                }
            }
            .padding(.vertical, 6)
        }
        .frame(maxHeight: 320)
        .fixedSize(horizontal: false, vertical: true)
        .background(c.code, in: RoundedRectangle(cornerRadius: OPRadius.sm))
        .clipShape(RoundedRectangle(cornerRadius: OPRadius.sm))
        .contextMenu { Button("Copy diff", systemImage: "doc.on.doc") { UIPasteboard.general.string = text } }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Diff")
        .accessibilityValue(lines.map(spoken).joined(separator: "\n"))
    }

    private func colours(_ line: Substring) -> (Color, Color) {
        if line.hasPrefix("@@") { return (c.info, .clear) }
        if line.hasPrefix("+") { return (c.successStrong, c.success.opacity(0.1)) }
        if line.hasPrefix("-") { return (c.dangerStrong, c.danger.opacity(0.1)) }
        return (c.codeForeground, .clear)
    }

    private func spoken(_ line: Substring) -> String {
        if line.hasPrefix("@@") { return "hunk " + line }
        if line.hasPrefix("+") { return "added " + line.dropFirst() }
        if line.hasPrefix("-") { return "removed " + line.dropFirst() }
        return "context " + line
    }
}

/// An image the agent generated. While it runs, a placeholder holds its place; once done, the picture (a file on the
/// machine, read like any other image here) with the prompt it was made from; if it failed, why. Its data is never in the item.
struct GeneratedImageView: View {
    let item: SessionItem
    @Binding var open: Set<String>
    @Environment(\.op) private var c

    var body: some View {
        let path = item.text("path") ?? ""
        let revised = (item.text("revisedPrompt") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let failure = item.text("failure") ?? ""
        let running = item.status == "running"
        let failed = item.status == "failed" || item.status == "blocked"
        let label = running ? "Generating an image" : failed ? "The image was not generated"
            : item.status == "completed" ? "Generated an image" : "Image generation"
        // Once there is a picture, it takes the step's place: the image, and the prompt under it.
        if !path.isEmpty && !running && !failed {
            VStack(alignment: .leading, spacing: 6) {
                MachineImage(path: path, label: revised.isEmpty ? "Generated image" : revised, wide: true)
                if !revised.isEmpty { revisedLine(revised) }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        } else {
        StepRow(item: item, icon: .icon(.image), label: label, summary: "", mono: false, open: $open, startsOpen: true,
                copies: revised.isEmpty ? [] : [("Copy prompt", revised)]) {
            if running {
                RoundedRectangle(cornerRadius: OPRadius.sm).fill(c.elevated)
                    .frame(maxWidth: 320).frame(height: 160)
                    .opBorder(c.border, radius: OPRadius.sm)
                    .pulsing()
                    .accessibilityLabel("The image is being generated")
            }
            if !running && !failed {
                Text("The image is not on this machine.").opFont(.footnote).foregroundStyle(c.faintForeground)
            }
            if !revised.isEmpty { revisedLine(revised) }
            if !failure.isEmpty {
                Text(verbatim: failure).opFont(.footnote).foregroundStyle(c.danger).textSelection(.enabled)
            }
        }
        }
    }

    private func revisedLine(_ revised: String) -> some View {
        (Text("Revised prompt: ").italic().foregroundStyle(c.faintForeground) + Text(verbatim: revised))
            .opFont(.footnote).foregroundStyle(c.mutedForeground).textSelection(.enabled)
    }
}

struct NoticeView: View {
    let item: SessionItem
    @Environment(\.op) private var c

    var body: some View {
        let text = (item.text("text") ?? item.text("message") ?? "").replacingOccurrences(of: "\n", with: " ")
        let tone = NoticeTone.of(item.body)
        let level = item.text("level")
        let icon: OPIcon? = level == "warning" ? .triangleAlert : level == "info" ? .info : nil
        HStack(alignment: .top, spacing: 8) {
            if let icon { icon.view(size: 14).frame(width: 16, height: 16) }
            Text(verbatim: text).opFont(.footnote).textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .foregroundStyle(tone == .danger ? c.danger : tone == .warning ? c.warning : c.mutedForeground)
        .contextMenu { Button("Copy", systemImage: "doc.on.doc") { UIPasteboard.general.string = text } }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel((tone == .danger ? "Error: " : level == "warning" ? "Warning: " : level == "info" ? "Information: " : "") + text)
    }
}

/// An objective the agent works toward across turns (Grok's /goal): one row, kept up to date where the goal was set.
/// It is never folded into a run of steps, so it draws the rule down its own left.
struct GoalStepView: View {
    let item: SessionItem
    @Binding var open: Set<String>
    @Environment(\.op) private var c

    var body: some View {
        let rows = GoalStep.rows(item.body)
        StepRow(item: item, icon: .icon(.target), label: "Goal", summary: item.text("objective") ?? "", mono: false, open: $open,
                copies: [("Copy objective", item.text("objective") ?? "")], state: GoalStep.state(item.body)) {
            Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 16, verticalSpacing: 6) {
                ForEach(rows, id: \.label) { row in
                    GridRow {
                        Text(row.label).opFont(.footnote).foregroundStyle(c.mutedForeground)
                        Text(verbatim: row.value).opFont(row.mono ? .mono : .footnote).foregroundStyle(c.foreground)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                }
            }
        }
        .padding(.leading, 12)
        .overlay(alignment: .leading) { Rectangle().fill(c.border).frame(width: 1) }
        .padding(.leading, 5)
    }
}

/// Where a goal stopped, in the agent's word for how: a divider like compaction's.
struct GoalEndView: View {
    let item: SessionItem
    @Environment(\.op) private var c

    var body: some View {
        let end = GoalStep.end(item.body)
        let rest = [end.time, end.turns].compactMap { $0 }
        HStack(spacing: 12) {
            Rectangle().fill(c.border).frame(height: 1)
            OPIcon.target.view(size: 14)
            HStack(spacing: 8) {
                Text(end.title)
                if let time = end.time { Text("· " + time).opFont(.mono) }
                if let turns = end.turns { Text("· " + turns) }
            }
            .lineLimit(1)
            .fixedSize()
            Rectangle().fill(c.border).frame(height: 1)
        }
        .opFont(.footnote)
        .foregroundStyle(c.faintForeground)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(([end.title] + rest).joined(separator: ", "))
    }
}

/// The model refused a turn and the agent retried it on another: a divider like compaction's.
struct ModelSwitchView: View {
    let item: SessionItem
    @Environment(\.op) private var c

    var body: some View {
        let words = StepText.modelSwitch(item.body)
        HStack(spacing: 12) {
            Rectangle().fill(c.border).frame(minWidth: 24, maxHeight: 1)
            OPIcon.shieldAlert.view(size: 14)
            Text(words)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
            Rectangle().fill(c.border).frame(minWidth: 24, maxHeight: 1)
        }
        .opFont(.footnote)
        .foregroundStyle(c.faintForeground)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(words)
    }
}

struct CompactionView: View {
    let item: SessionItem
    @Environment(\.op) private var c

    var body: some View {
        let sizes = item.status == "completed" ? StepText.compactionSizes(before: item.body["before"], after: item.body["after"]) : nil
        HStack(spacing: 12) {
            Rectangle().fill(c.border).frame(height: 1)
            OPIcon.scissors.view(size: 14)
            Group {
                switch item.status {
                case "running":
                    HStack(spacing: 8) {
                        Text("Compacting the conversation")
                        OPPulseDots(dot: 4, color: c.faintForeground)
                    }
                case "completed":
                    if let sizes {
                        ViewThatFits(in: .horizontal) {
                            HStack(spacing: 8) { Text("Earlier turns summarised"); Text(sizes).opFont(.mono) }
                            VStack(spacing: 0) { Text("Earlier turns summarised"); Text(sizes).opFont(.mono) }
                        }
                    } else {
                        Text("Earlier turns summarised")
                    }
                default:
                    Text("The conversation was not compacted")
                }
            }
            .lineLimit(1)
            .fixedSize()
            Rectangle().fill(c.border).frame(height: 1)
        }
        .opFont(.footnote)
        .foregroundStyle(c.faintForeground)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(item.status == "running" ? "Compacting the conversation, working"
                            : item.status == "completed" ? "Earlier turns summarised" + (sizes.map { ", " + $0.dropFirst(2) } ?? "")
                            : "The conversation was not compacted")
    }
}

/// The agent started a new conversation in this session (Claude's /clear); what came before stays above.
struct ResetView: View {
    let item: SessionItem
    @Environment(\.op) private var c

    var body: some View {
        let trigger = item.text("trigger") ?? ""
        HStack(spacing: 12) {
            Rectangle().fill(c.border).frame(height: 1)
            OPIcon.symbol("arrow.counterclockwise").view(size: 14)
            HStack(spacing: 8) {
                Text("Conversation cleared")
                if !trigger.isEmpty { Text("· " + trigger).opFont(.mono) }
            }
            .lineLimit(1)
            .fixedSize()
            Rectangle().fill(c.border).frame(height: 1)
        }
        .opFont(.footnote)
        .foregroundStyle(c.faintForeground)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Conversation cleared")
    }
}

/// What a newer host sends that this build can't draw: shown as data, never a crash.
struct UnknownView: View {
    let what: String
    let text: String
    @State private var expanded = false
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button {
                withAnimation(.easeInOut(duration: 0.15)) { expanded.toggle() }
            } label: {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    OPIcon.chevronRight.view(size: 10).foregroundStyle(c.faintForeground)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                    Text(verbatim: "Outpost does not know how to show this yet (\(what)).")
                        .opFont(.footnote).foregroundStyle(c.mutedForeground)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .padding(.horizontal, 12).padding(.vertical, 10)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityValue(expanded ? "expanded" : "collapsed")
            if expanded {
                CodeBlock(text: text)
                    .padding([.horizontal, .bottom], 12)
                    .transition(.opacity)
            }
        }
        .overlay(RoundedRectangle(cornerRadius: OPRadius.lg).strokeBorder(c.borderStrong, style: StrokeStyle(lineWidth: 1, dash: [3, 3])))
    }
}

// MARK: - Requests

struct RequestItemView: View {
    let item: SessionItem
    let model: SessionScreenModel
    @Environment(\.insideSubagent) private var insideSubagent

    var body: some View {
        if let id = item.text("requestId"), let request = model.view.state.requests[id] {
            if request.status == "pending" && model.pinnedRequest?.id == request.id && !insideSubagent {
                EmptyView()
            } else if request.status == "pending" {
                RequestCard(request: request, model: model, pinned: false)
            } else {
                ResolvedRequest(request: request, model: model)
            }
        }
    }
}

enum RequestIcon {
    static func of(_ kind: RequestKind) -> OPIcon {
        switch kind {
        case "question": .messageCircleQuestion
        case "plan": .listChecks
        // The request-card note proposes questionmark.shield, which doesn't exist; the lucide mark ships instead.
        default: .shieldQuestion
        }
    }
}

struct WaitingMarker: View {
    let request: SessionRequest
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 8) {
            RequestIcon.of(request.kind).view(size: 14).foregroundStyle(c.warning)
            Text(request.title).fontWeight(.semibold).foregroundStyle(c.foreground).lineLimit(1)
            Spacer(minLength: 4)
            HStack(spacing: 6) {
                Circle().fill(c.warning).frame(width: 6, height: 6).pulsing()
                Text("Needs you")
            }
            .foregroundStyle(c.warning)
        }
        .opFont(.footnote)
        .padding(.vertical, 4)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(request.title), needs you")
    }
}

/// The one-line outcome; tapping it opens the original card, read-only, with what was chosen.
struct ResolvedRequest: View {
    let request: SessionRequest
    let model: SessionScreenModel
    var preview = false
    @State private var expanded = false
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button {
                withAnimation(.easeInOut(duration: 0.15)) { expanded.toggle() }
            } label: {
                HStack(spacing: 0) {
                    ResolvedRequestRow(request: request)
                    OPIcon.chevronRight.view(size: 12).foregroundStyle(c.faintForeground)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityValue(expanded ? "expanded" : "collapsed")
            if expanded {
                RequestCard(request: request, model: model, pinned: false, preview: preview)
                    .transition(.opacity)
            }
        }
    }
}

struct ResolvedRequestRow: View {
    let request: SessionRequest
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 8) {
            RequestIcon.of(request.kind).view(size: 14).foregroundStyle(c.faintForeground)
            Text(outcome).fontWeight(.semibold).foregroundStyle(c.foreground).fixedSize()
            Text(detail).foregroundStyle(c.mutedForeground).lineLimit(1)
            if let by = request.resolution?.by, by != "user" {
                Text(by == "host" ? "by the machine" : "by the agent").foregroundStyle(c.faintForeground).fixedSize()
            }
            Spacer(minLength: 0)
        }
        .opFont(.footnote)
        .frame(minHeight: 24)
        .accessibilityElement(children: .combine)
    }

    private var outcome: String { Self.outcome(request) }

    static func outcome(_ request: SessionRequest) -> String {
        let decision = request.resolution?.decision ?? ""
        if request.status == "expired" { return "Expired before it was answered" }
        if request.status == "cancelled" { return "No longer needed" }
        switch request.kind {
        case "question":
            if decision == "accept" { return "Answered" }
            return request.resolution?.feedback?.isEmpty == false ? "Discussed" : "Skipped"
        case "plan": return ["accept": "Plan approved", "cancel": "Plan abandoned"][decision] ?? "Kept planning"
        default:
            if request.kind == "elicitation" {
                let accepted = request.detail["url"]?.stringValue != nil ? "Acknowledged" : "Submitted"
                return ["accept": accepted, "decline": "Declined", "cancel": "Cancelled"][decision] ?? "Answered"
            }
            return ["accept": "Allowed", "accept_session": "Allowed for this session", "decline": "Denied",
                    "cancel": "Denied and stopped"][decision] ?? "Answered"
        }
    }

    private var detail: String {
        let answers = request.resolution?.answers.map { $0.values.flatMap { $0 } } ?? []
        let candidates: [String?] = [answers.joined(separator: ", "), request.detail["command"]?.stringValue,
                                     request.detail["paths"]?[0]?.stringValue, request.title]
        for candidate in candidates {
            if let candidate, !candidate.isEmpty { return candidate }
        }
        return ""
    }
}

extension JSONValue {
    subscript(index: Int) -> JSONValue? {
        if case .array(let a) = self, a.indices.contains(index) { a[index] } else { nil }
    }
}

/// The pending card: title, what's asked, the options reversed so the positive action is last.
struct RequestCard: View {
    let request: SessionRequest
    let model: SessionScreenModel
    let pinned: Bool
    var pendingCount = 1
    var preview = false
    var maxBody: CGFloat? = nil
    var collapsed = false
    var fill = false
    var onToggle: (() -> Void)? = nil
    @State private var browsing: BrowsedLink?
    @State private var copied = false
    @State private var showsChanges = false
    @State private var showsSchema = false
    @FocusState private var chatFocused: Bool
    @FocusState private var typing: String?
    @State private var bodyHeight: CGFloat?
    @State private var armed = false
    @State private var reads: [String: ReadState] = [:]
    @Environment(\.op) private var c
    @Environment(\.layoutIsRegular) private var regular

    /// Positive answers wait a moment after a card appears, so a tap meant for the last one can't land on it,
    /// and until every scrolled region has been read to its end. Refusing never waits.
    private var ready: Bool { (armed || preview) && !reads.values.contains(where: \.unread) }

    private func reading(_ region: String) -> Binding<ReadState> {
        Binding(get: { reads[region] ?? ReadState() }, set: { reads[region] = $0 })
    }

    private static let known: Set<String> = ["command", "file_change", "tool", "question", "elicitation", "plan"]

    private var resolved: Bool { request.status != "pending" }

    /// A sub-agent's question: a message typed below would go to this session, not to the sub-agent.
    private var fromChild: Bool { model.view.state.items.first { $0.id == request.itemId }?.parentItemId != nil }

    private var link: String? { request.kind == "elicitation" ? request.detail["url"]?.stringValue : nil }

    private var webLink: URL? {
        guard let link, let url = URL(string: link), WebLink.opens(url) else { return nil }
        return url
    }

    private var isForm: Bool { request.kind == "elicitation" && link == nil && !request.questions.isEmpty }

    private var unmappedForm: Bool { request.kind == "elicitation" && link == nil && request.questions.isEmpty }

    private var showsTool: Bool { request.kind == "tool" || request.kind == "elicitation" || !Self.known.contains(request.kind.rawValue) }

    private var opened: Bool { model.openedLinks.contains(request.id) }

    private var draft: RequestDraft {
        resolved ? RequestDraft(resolution: request) : model.requestDrafts[request.id] ?? RequestDraft(defaults: request)
    }

    private func edit(_ change: (inout RequestDraft) -> Void) {
        var d = model.requestDrafts[request.id] ?? RequestDraft(defaults: request)
        change(&d)
        model.requestDrafts[request.id] = d
    }

    /// Declining with a note reaches the agent as the user's words; only offered where the harness lists decline.
    private var canChat: Bool {
        request.kind == "question" && request.answer == "live" && request.options.contains { $0.decision == "decline" }
    }

    var body: some View {
        let sent = model.answering.contains(request.id) || resolved
        VStack(alignment: .leading, spacing: 0) {
            if let onToggle {
                Button(action: onToggle) { heading.contentShape(Rectangle()) }
                    .buttonStyle(.plain)
                    .accessibilityHint(collapsed ? "Shows the question" : "Hides the question")
            } else {
                heading
            }
            if collapsed {
                EmptyView()
            } else if fill {
                ScrollViewReader { proxy in
                    ScrollView {
                        content(sent: sent).frame(maxWidth: .infinity, alignment: .leading)
                            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { bodyHeight = $0 + 8 }
                            .readsContent(reading("card"))
                    }
                    .tracksReading(reading("card"))
                    .scrollBounceBehavior(.basedOnSize)
                    .scrollDismissesKeyboard(.interactively)
                    .contentMargins(.vertical, 4, for: .scrollContent)
                    .frame(maxHeight: bodyHeight ?? .infinity)
                    .onChange(of: bodyHeight) { _, _ in reveal(typing, proxy) }
                    .onChange(of: typing) { _, field in reveal(field, proxy) }
                }
            } else if let maxBody {
                ScrollViewReader { proxy in
                    ScrollView { content(sent: sent).frame(maxWidth: .infinity, alignment: .leading).readsContent(reading("card")) }
                        .tracksReading(reading("card"))
                        .scrollBounceBehavior(.basedOnSize)
                        .scrollDismissesKeyboard(.interactively)
                        .contentMargins(.vertical, 4, for: .scrollContent)
                        .frame(maxHeight: maxBody)
                        .fixedSize(horizontal: false, vertical: true)
                        .onChange(of: maxBody) { _, _ in reveal(typing, proxy) }
                        .onChange(of: typing) { _, field in reveal(field, proxy) }
                }
            } else {
                content(sent: sent)
            }
            if !collapsed, reads["card"]?.unread == true { moreBelow.padding(.top, 6) }
            if !collapsed { footer(sent: sent) }
        }
        .padding(collapsed ? 10 : 12)
        .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.md))
        .opBorder(c.border, radius: OPRadius.md)
        .accessibilityElement(children: .contain)
        .sheet(item: $browsing) { link in
            RequestSafariView(url: link.url).ignoresSafeArea()
        }
        .task(id: request.id) {
            armed = false
            try? await Task.sleep(for: .milliseconds(700))
            armed = !Task.isCancelled
        }
    }

    private var moreBelow: some View {
        HStack(spacing: 4) {
            OPIcon.chevronDown.view(size: 10)
            Text("Scroll to the end to allow").opFont(.caption)
        }
        .foregroundStyle(c.warning)
    }

    private func reveal(_ field: String?, _ proxy: ScrollViewProxy) {
        guard let field else { return }
        Task {
            try? await Task.sleep(for: .milliseconds(300))
            withAnimation(.easeOut(duration: 0.2)) { proxy.scrollTo("typed-\(field)", anchor: .bottom) }
        }
    }

    private var heading: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            RequestIcon.of(request.kind).view(size: 14).foregroundStyle(resolved ? c.faintForeground : c.warning)
            Text(request.title).opFont(.bodyStrong).foregroundStyle(c.foreground)
                .accessibilityAddTraits(.isHeader)
            Spacer(minLength: 0)
            if pinned && pendingCount > 1 {
                Text("1 of \(pendingCount)").opFont(.caption2).monospacedDigit().foregroundStyle(c.warning)
                    .padding(.horizontal, 6).padding(.vertical, 1)
                    .background(c.warning.opacity(0.15), in: Capsule())
            }
            if onToggle != nil {
                OPIcon.chevronDown.view(size: 12).foregroundStyle(c.mutedForeground)
                    .rotationEffect(.degrees(collapsed ? 180 : 0))
            }
        }
    }

    @ViewBuilder private func content(sent: Bool) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            if let command = request.detail["command"]?.stringValue {
                CodeBlock(text: ApprovalText.visible(command), reading: reading("command")).padding(.top, 12)
                if reads["command"]?.unread == true { moreBelow.padding(.top, 4) }
            }
            if case .array(let paths)? = request.detail["paths"] {
                pathRows(paths.compactMap(\.stringValue)).padding(.top, 12)
                if !siblingChanges.isEmpty { changesDisclosure.padding(.top, 8) }
            }
            if let message = request.detail["message"]?.stringValue, !message.isEmpty {
                Text(message).opFont(.footnote).foregroundStyle(c.foreground).padding(.top, 8)
            }
            if request.kind == "plan", let plan = request.detail["plan"]?.stringValue {
                ScrollView { MarkdownView(text: plan).padding(12).readsContent(reading("plan")) }
                    .frame(maxHeight: 240)
                    .fixedSize(horizontal: false, vertical: true)
                    .tracksReading(reading("plan"))
                    .background(c.background, in: RoundedRectangle(cornerRadius: OPRadius.sm))
                    .opBorder(c.border, radius: OPRadius.sm)
                    .padding(.top, 12)
                if reads["plan"]?.unread == true { moreBelow.padding(.top, 4) }
            }
            if let link { destination(link, sent: sent).padding(.top, 8) }
            if showsTool, let tool = request.detail["tool"]?.stringValue, !tool.isEmpty {
                Text(verbatim: Self.toolName(tool)).opFont(.mono).foregroundStyle(c.mutedForeground)
                    .padding(.top, 8)
                    .accessibilityValue(tool)
            }
            if showsTool, let input = request.detail["input"], request.detail["command"] == nil, input.hasContent {
                JSONOrText(value: input).padding(.top, 8)
            }
            if unmappedForm { unmapped.padding(.top, 8) }
            if wizard {
                wizardTabs.padding(.top, 12)
                if draft.tab < request.questions.count {
                    questionBlock(request.questions[draft.tab], sent: sent).padding(.top, 12)
                        .id(request.questions[draft.tab].id)
                } else {
                    review.padding(.top, 12)
                }
            } else {
                ForEach(request.questions, id: \.id) { question in
                    questionBlock(question, sent: sent).padding(.top, 12)
                }
            }
            if let blocked = request.detail["blockedPath"]?.stringValue {
                Text("Needs access to \(blocked)").opFont(.footnote).foregroundStyle(c.mutedForeground).padding(.top, 8)
            }
        }
    }

    @ViewBuilder private func footer(sent: Bool) -> some View {
        buttons(sent: sent).padding(.top, 12)
        if resolved, let note = request.resolution?.feedback, !note.isEmpty {
            Text(note).opFont(.footnote).foregroundStyle(c.mutedForeground).padding(.top, 6)
        } else if !resolved, canChat, canAct {
            chatAbout(sent: sent).padding(.top, 10)
        }
    }

    static func toolName(_ name: String) -> String {
        let parts = name.components(separatedBy: "__")
        guard parts.count >= 3, parts[0] == "mcp" else { return name }
        return "\(parts[1]) · \(parts.dropFirst(2).joined(separator: "__"))"
    }

    private func pathRows(_ paths: [String]) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            ForEach(Array(paths.enumerated()), id: \.offset) { _, path in
                Text(verbatim: ApprovalText.visible(path)).opFont(.mono).foregroundStyle(c.codeForeground)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 6)
                    .frame(maxWidth: .infinity, minHeight: 32, alignment: .leading)
                    .background(c.code, in: RoundedRectangle(cornerRadius: OPRadius.sm))
                    .contentShape(RoundedRectangle(cornerRadius: OPRadius.sm))
                    .contextMenu { Button("Copy path", systemImage: "doc.on.doc") { UIPasteboard.general.string = path } }
                    .accessibilityLabel(path)
            }
        }
    }

    private var siblingChanges: [FileChangeStep.Change] {
        guard request.kind == "file_change" else { return [] }
        let items = model.view.state.items
        let end = items.firstIndex { $0.id == request.itemId } ?? items.endIndex
        guard let sibling = items[..<end].last(where: {
            $0.type == "file_change" && $0.turnId == request.turnId && ["running", "waiting"].contains($0.status.rawValue)
        }) else { return [] }
        return FileChangeStep(sibling.body).changes.filter { !$0.diff.isEmpty }
    }

    private var changesDisclosure: some View {
        let changes = siblingChanges
        return VStack(alignment: .leading, spacing: 8) {
            Button {
                withAnimation(.easeInOut(duration: 0.15)) { showsChanges.toggle() }
            } label: {
                HStack(spacing: 4) {
                    OPIcon.chevronRight.view(size: 12).rotationEffect(.degrees(showsChanges ? 90 : 0))
                    Text("Show changes").opFont(.footnote)
                }
                .foregroundStyle(c.mutedForeground)
                .contentShape(Rectangle().inset(by: -8))
            }
            .buttonStyle(.plain)
            .accessibilityValue(showsChanges ? "expanded" : "collapsed")
            if showsChanges {
                ForEach(Array(changes.enumerated()), id: \.offset) { _, change in
                    if changes.count > 1 {
                        Text(verbatim: change.path).opFont(.monoSmall).foregroundStyle(c.mutedForeground)
                            .lineLimit(1).truncationMode(.head)
                    }
                    StepDiff(text: change.diff.hasSuffix("\n") ? String(change.diff.dropLast()) : change.diff)
                }
                .transition(.opacity)
            }
        }
    }

    private func destination(_ link: String, sent: Bool) -> some View {
        HStack(spacing: 0) {
            let origin = WebLink.origin(link)
            (Text(verbatim: origin ?? ApprovalText.visible(link)).foregroundStyle(c.foreground)
                + Text(verbatim: origin == nil ? "" : "  " + ApprovalText.visible(link)).foregroundStyle(c.faintForeground))
                .opFont(.mono)
                .lineLimit(1).truncationMode(.tail)
                .padding(.leading, 10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .accessibilityLabel("Destination, \(webLink?.host() ?? link)")
                .accessibilityValue(link)
            Button {
                UIPasteboard.general.string = link
                UINotificationFeedbackGenerator().notificationOccurred(.success)
                copied = true
                Task { try? await Task.sleep(for: .seconds(1.5)); copied = false }
            } label: {
                (copied ? OPIcon.check : OPIcon.symbol("doc.on.doc")).view(size: 14)
                    .foregroundStyle(copied ? c.success : c.mutedForeground)
                    .frame(width: 32, height: 36)
                    .contentShape(Rectangle().inset(by: -6))
            }
            .buttonStyle(.plain)
            .accessibilityLabel(copied ? "Copied" : "Copy link")
            if let webLink, canAct, !sent, request.answer == "live" {
                Button { open(webLink) } label: {
                    OPIcon.symbol("arrow.up.right.square").view(size: 14).foregroundStyle(c.accent)
                        .frame(width: 32, height: 36)
                        .contentShape(Rectangle().inset(by: -6))
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Open")
            }
        }
        .frame(minHeight: 36)
        .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.sm))
        .opBorder(c.border, radius: OPRadius.sm)
        .contextMenu {
            Button("Copy link", systemImage: "doc.on.doc") { UIPasteboard.general.string = link }
            if let webLink, canAct, !sent {
                Button("Open in Safari", systemImage: "safari") {
                    model.markOpened(request.id)
                    UIApplication.shared.open(webLink)
                }
            }
        }
    }

    private func open(_ url: URL) {
        model.markOpened(request.id)
        browsing = BrowsedLink(url: url)
    }

    private var unmapped: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("This form can’t be shown here.").opFont(.footnote).foregroundStyle(c.mutedForeground)
            if let schema = request.detail["schema"], schema.hasContent {
                Button {
                    withAnimation(.easeInOut(duration: 0.15)) { showsSchema.toggle() }
                } label: {
                    HStack(spacing: 4) {
                        OPIcon.chevronRight.view(size: 12).rotationEffect(.degrees(showsSchema ? 90 : 0))
                        Text("Details").opFont(.footnote)
                    }
                    .foregroundStyle(c.mutedForeground)
                    .contentShape(Rectangle().inset(by: -8))
                }
                .buttonStyle(.plain)
                .accessibilityValue(showsSchema ? "expanded" : "collapsed")
                if showsSchema { JSONOrText(value: schema).transition(.opacity) }
            }
        }
    }

    private var wizard: Bool { request.kind == "question" && request.questions.count >= 2 && !resolved }

    private var hints: Bool { pinned && HardwareKeyboard.shared.connected }

    private func key(for option: SessionRequestOption) -> Character? {
        guard pinned, request.kind != "question", !isForm else { return nil }
        if option.decision == "accept" { return link != nil ? nil : "y" }
        let refusal = request.options.contains { $0.decision == "decline" } ? "decline" : "cancel"
        return option.decision == refusal ? "n" : nil
    }

    private var canAct: Bool { model.canSteer || preview }

    private func answer(_ decision: String, _ answers: [String: [String]]?) {
        guard !preview else { return }
        Task { await model.answer(request, decision: decision, answers: answers) }
    }

    @ViewBuilder private func chatAbout(sent: Bool) -> some View {
        let chat = draft.chat
        if draft.chatting {
            HStack(spacing: 6) {
                TextField("", text: Binding(get: { draft.chat }, set: { text in edit { $0.chat = text } }),
                          prompt: Text("Chat about this").foregroundStyle(c.faintForeground), axis: .vertical)
                    .lineLimit(1...4)
                    .opField()
                    .focused($chatFocused)
                    .disabled(sent)
                    .onSubmit(sendChat)
                    .onKeyPress(.escape) {
                        chatFocused = false
                        return .handled
                    }
                Button(action: sendChat) {
                    OPIcon.arrowUp.view(size: 12).foregroundStyle(c.accent)
                        .frame(width: 28, height: 28)
                        .overlay(RoundedRectangle(cornerRadius: OPRadius.md).strokeBorder(c.accent.opacity(0.55), lineWidth: 1))
                        .contentShape(Rectangle().inset(by: -8))
                }
                .buttonStyle(.plain)
                .disabled(sent || chat.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                .opacity(chat.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? 0.5 : 1)
                .accessibilityLabel("Send")
            }
        } else {
            Button {
                edit { $0.chatting = true }
                chatFocused = true
            } label: {
                Text("Chat about this").opFont(.footnote).foregroundStyle(c.mutedForeground)
                    .contentShape(Rectangle().inset(by: -8))
            }
            .buttonStyle(.plain)
            .disabled(sent)
        }
    }

    private func sendChat() {
        let text = draft.chat.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty, !preview else { return }
        Task { await model.answer(request, decision: "decline", feedback: text) }
    }

    private func go(to tab: Int) {
        withAnimation(.easeInOut(duration: 0.15)) { edit { $0.tab = tab } }
    }

    private func next() { go(to: min(draft.tab + 1, request.questions.count)) }

    /// One tab per question, named by its header or Q1, Q2…, then Submit; a tick marks an answered one.
    private var wizardTabs: some View {
        ScrollViewReader { proxy in
            ScrollView(.horizontal) {
                HStack(spacing: 0) {
                    ForEach(Array(request.questions.enumerated()), id: \.element.id) { index, q in
                        tabButton(q.header?.isEmpty == false ? q.header! : "Q\(index + 1)", index: index,
                                  answered: !(answers[q.id] ?? []).isEmpty)
                    }
                    tabButton("Submit", index: request.questions.count, answered: false)
                }
            }
            .scrollIndicators(.hidden)
            .onChange(of: draft.tab) { _, t in withAnimation { proxy.scrollTo(t, anchor: .center) } }
        }
        .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
        .padding(.horizontal, -4)
    }

    private func tabButton(_ title: String, index: Int, answered: Bool) -> some View {
        let selected = draft.tab == index
        return Button { go(to: index) } label: {
            HStack(spacing: 4) {
                if answered { OPIcon.check.view(size: 12).foregroundStyle(c.success).accessibilityLabel("Answered") }
                Text(title).opFont(.footnoteStrong).lineLimit(1)
                    .foregroundStyle(selected ? c.foreground : c.mutedForeground)
            }
            .padding(.vertical, 8).padding(.horizontal, 12)
            .overlay(alignment: .bottom) { if selected { Rectangle().fill(c.accent).frame(height: 2) } }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .id(index)
        .accessibilityAddTraits(selected ? [.isSelected, .isHeader] : [])
    }

    /// The Submit tab: each question with its answer, tap to change it.
    private var review: some View {
        VStack(alignment: .leading, spacing: 4) {
            ForEach(Array(request.questions.enumerated()), id: \.element.id) { index, q in
                let value = answers[q.id] ?? []
                Button { go(to: index) } label: {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(q.text).opFont(.footnote).foregroundStyle(c.mutedForeground)
                        if value.isEmpty {
                            Text("Not answered").opFont(.footnote).italic().foregroundStyle(c.mutedForeground)
                        } else {
                            Text(value.joined(separator: ", ")).opFont(.footnoteStrong).foregroundStyle(c.foreground)
                        }
                    }
                    .padding(.vertical, 6).padding(.horizontal, 8)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .padding(.horizontal, -8)
                .accessibilityLabel("\(q.text): \(value.isEmpty ? "not answered" : value.joined(separator: ", "))")
                .accessibilityHint("Change this answer")
            }
        }
    }

    private var answers: [String: [String]] { answers(draft) }

    private func answers(_ d: RequestDraft) -> [String: [String]] {
        var out: [String: [String]] = [:]
        for q in request.questions {
            if isForm {
                if let value = FormAnswer.value(q, picked: d.picked[q.id] ?? [], typed: d.typed[q.id] ?? "",
                                                touched: d.touched.contains(q.id)) { out[q.id] = value }
            } else {
                out[q.id] = QuestionAnswer.values(q, picked: d.picked[q.id] ?? [], typed: d.typed[q.id] ?? "")
            }
        }
        return out
    }

    private var complete: Bool {
        if isForm {
            let a = answers
            return request.questions.allSatisfy { q in
                (q.optional == true || a[q.id] != nil) && FormAnswer.misfit(q, typed: draft.typed[q.id] ?? "") == nil
            }
        }
        return request.questions.isEmpty || QuestionAnswer.complete(request.questions, answers)
    }

    private var canAccept: Bool { complete && (link == nil || (webLink != nil && opened)) }

    @ViewBuilder private func buttons(sent: Bool) -> some View {
        if resolved {
            HStack(spacing: 6) {
                let decision = request.resolution?.decision ?? ""
                let positive = ["accept", "accept_session"].contains(decision) && request.status == "resolved"
                (positive ? OPIcon.check : OPIcon.symbol("xmark")).view(size: 12)
                    .foregroundStyle(positive ? c.success : c.mutedForeground)
                Text(ResolvedRequestRow.outcome(request)).opFont(.footnoteStrong).foregroundStyle(c.foreground)
                if let by = request.resolution?.by, by != "user" {
                    Text(by == "host" ? "by the machine" : "by the agent").opFont(.footnote).foregroundStyle(c.faintForeground)
                }
                Spacer(minLength: 0)
                if let webLink, request.resolution?.decision == "accept" {
                    Button { browsing = BrowsedLink(url: webLink) } label: {
                        OPIcon.symbol("arrow.up.right.square").view(size: 14).foregroundStyle(c.mutedForeground)
                            .contentShape(Rectangle().inset(by: -10))
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Reopen link")
                }
            }
            .accessibilityElement(children: .contain)
        } else if request.answer == "message" && (request.kind != "question" || request.questions.isEmpty) {
            if !fromChild {
                Text("Reply with a message below to answer.").opFont(.footnote).foregroundStyle(c.mutedForeground)
            }
        } else if request.answer == "none" {
            Text("This can only be answered on the machine.").opFont(.footnote).foregroundStyle(c.mutedForeground)
        } else {
            VStack(alignment: .leading, spacing: 8) {
                if !canAct {
                    Text("This device can only view this session.").opFont(.footnote).foregroundStyle(c.mutedForeground)
                } else if pinned && request.answer == "message" && !fromChild {
                    Text("Reply with a message below to answer.").opFont(.footnote).foregroundStyle(c.mutedForeground)
                }
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 6) {
                        Spacer(minLength: 0)
                        optionButtons(sent: sent, stacked: false)
                        nextButton(stacked: false)
                    }
                    VStack(spacing: 6) {
                        optionButtons(sent: sent, stacked: true)
                        nextButton(stacked: true)
                    }
                }
            }
        }
    }

    /// On a question tab that needs one, Next sits in the button row beside Skip.
    @ViewBuilder private func nextButton(stacked: Bool) -> some View {
        let tab = draft.tab
        if wizard, tab < request.questions.count, request.questions[tab].multi || request.questions[tab].freeText {
            let q = request.questions[tab]
            Button { next() } label: {
                Text("Next").lineLimit(1).frame(maxWidth: stacked ? .infinity : nil)
            }
            .opStyle(.accentOutline, size: .small)
            .disabled((answers[q.id] ?? []).isEmpty || !canAct)
        }
    }

    @ViewBuilder private func optionButtons(sent: Bool, stacked: Bool) -> some View {
        let onReview = draft.tab == request.questions.count
        ForEach(request.options.reversed().filter { !wizard || $0.decision != "accept" || onReview },
                id: \.decision) { option in
            let isAccept = option.decision == "accept"
            let shortcut = key(for: option)
            Button {
                UIImpactFeedbackGenerator(style: .light).impactOccurred()
                answer(option.decision, isAccept && !request.questions.isEmpty ? answers : nil)
            } label: {
                HStack(spacing: 8) {
                    Text(option.decision == "cancel" && option.label == "Deny and stop" ? "Stop"
                         : link != nil && isAccept ? "Done"
                         : (wizard || isForm) && isAccept ? "Submit" : option.label)
                        .lineLimit(1).fixedSize(horizontal: !stacked, vertical: false)
                    if hints, let shortcut { KeyHint(key: String(shortcut).uppercased()) }
                }
                .frame(maxWidth: stacked ? .infinity : nil)
            }
            .opStyle(isAccept || option.decision == "accept_session" ? .accentOutline
                     : option.decision == "cancel" ? .dangerOutline : .outline, size: .small)
            .disabled(sent || !canAct || (isAccept && !canAccept) || (!["decline", "cancel"].contains(option.decision) && !ready))
            .accessibilityHint(option.warning ?? "")
            .keyboardShortcut(shortcut.map { KeyboardShortcut(KeyEquivalent($0), modifiers: []) })
        }
    }

    private func choose(_ q: SessionQuestion, _ label: String) {
        UISelectionFeedbackGenerator().selectionChanged()
        let had = draft.picked[q.id] ?? []
        if q.multi {
            edit {
                $0.touched.insert(q.id)
                $0.picked[q.id, default: []].toggle(label)
            }
            return
        }
        edit {
            $0.touched.insert(q.id)
            $0.picked[q.id] = isForm && had.contains(label) ? [] : [label]
            $0.typed[q.id] = ""
        }
        if isForm { return }
        if request.questions.count == 1 {
            answer("accept", answers)
        } else {
            next()
        }
    }

    @ViewBuilder private func questionBlock(_ q: SessionQuestion, sent: Bool) -> some View {
        let d = draft
        VStack(alignment: .leading, spacing: 8) {
            if let header = q.header, !header.isEmpty, !wizard {
                Text(header).opFont(.caption2).fontWeight(.semibold).foregroundStyle(c.mutedForeground)
                    .padding(.horizontal, 6).padding(.vertical, 2)
                    .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.sm))
            }
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(q.text).opFont(.footnoteMedium).foregroundStyle(c.foreground)
                    .fixedSize(horizontal: false, vertical: true)
                if isForm, q.optional == true {
                    Text("optional").opFont(.caption).foregroundStyle(c.faintForeground)
                }
            }
            if q.multi { Text("Choose any that apply.").opFont(.footnote).foregroundStyle(c.mutedForeground) }
            VStack(spacing: 6) {
                let numbered = pinned && !q.multi && !isForm && (wizard || request.questions.count == 1)
                ForEach(Array(q.options.enumerated()), id: \.element.label) { index, option in
                    let on = (d.picked[q.id] ?? []).contains(option.label)
                    let digit: Character? = numbered && index < 9 ? Character(String(index + 1)) : nil
                    Button { choose(q, option.label) } label: {
                        HStack(alignment: .top, spacing: 10) {
                            Group {
                                if q.multi { RoundedRectangle(cornerRadius: 4).fill(on ? c.accent : .clear) } else { Circle().fill(on ? c.accent : .clear) }
                            }
                            .frame(width: 14, height: 14)
                            .overlay { if !on { (q.multi ? AnyShape(RoundedRectangle(cornerRadius: 4)) : AnyShape(Circle())).stroke(c.borderStrong, lineWidth: 1) } }
                            .overlay { if on { OPIcon.check.view(size: 10).foregroundStyle(c.onAccent) } }
                            .padding(.top, 1)
                            VStack(alignment: .leading, spacing: 1) {
                                Text(option.label).opFont(.footnoteMedium).foregroundStyle(c.foreground)
                                if let d = option.description { Text(d).opFont(.footnote).foregroundStyle(c.mutedForeground) }
                            }
                            Spacer(minLength: 0)
                            if hints, let digit { KeyHint(key: String(digit)).foregroundStyle(c.mutedForeground) }
                        }
                        .padding(.vertical, 6).padding(.horizontal, 10)
                        .background(on ? c.accentSubtle : c.card, in: RoundedRectangle(cornerRadius: OPRadius.sm))
                        .opBorder(on ? c.accent : c.border, radius: OPRadius.sm)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(sent || !canAct || !ready)
                    .keyboardShortcut(digit.map { KeyboardShortcut(KeyEquivalent($0), modifiers: []) })
                    .accessibilityValue(on ? "selected" : "not selected")
                }
            }
            if q.freeText {
                TextField("", text: Binding(get: { draft.typed[q.id] ?? "" }, set: { text in
                    edit {
                        $0.touched.insert(q.id)
                        $0.typed[q.id] = text
                        if !q.multi, !text.trimmingCharacters(in: .whitespaces).isEmpty { $0.picked[q.id] = [] }
                    }
                }), prompt: Text(placeholder(q)).foregroundStyle(c.faintForeground))
                .opField()
                .focused($typing, equals: q.id)
                .id("typed-\(q.id)")
                .keyboardType(q.input == nil ? .default : .numbersAndPunctuation)
                .submitLabel(request.questions.count == 1 || isForm ? .send : .next)
                .onSubmit {
                    if isForm {
                        if canAccept, ready { answer("accept", answers) }
                    } else if ready, !(answers[q.id] ?? []).isEmpty {
                        if wizard { next() } else { answer("accept", answers) }
                    }
                }
                .accessibilityLabel(isForm ? q.text : "Your own answer: \(q.text)")
                .disabled(sent || !canAct)
                if isForm, let misfit = FormAnswer.misfit(q, typed: d.typed[q.id] ?? "") {
                    Text(misfit).opFont(.footnote).foregroundStyle(c.danger)
                }
            }
        }
    }

    private func placeholder(_ q: SessionQuestion) -> String {
        if !q.options.isEmpty { return "Other: type your own answer" }
        return q.input == nil ? "Type an answer" : "Type a number"
    }
}

enum FormAnswer {
    static func value(_ q: SessionQuestion, picked: [String], typed: String, touched: Bool) -> [String]? {
        let set = touched || q.default != nil
        if !q.freeText {
            return !picked.isEmpty || (q.multi && (set || q.optional != true)) ? picked : nil
        }
        if q.input != nil {
            let text = typed.trimmingCharacters(in: .whitespacesAndNewlines)
            return text.isEmpty ? nil : [text]
        }
        return !typed.isEmpty || set ? [typed] : nil
    }

    static func misfit(_ q: SessionQuestion, typed: String) -> String? {
        let text = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let input = q.input, !text.isEmpty else { return nil }
        switch input {
        case .integer:
            return text.wholeMatch(of: /[+-]?\d+/) != nil && Int64(text.hasPrefix("+") ? String(text.dropFirst()) : text) != nil
                ? nil : "Enter a whole number."
        default:
            return text.wholeMatch(of: /[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?/) != nil && Double(text)?.isFinite == true
                ? nil : "Enter a number."
        }
    }
}

private struct BrowsedLink: Identifiable {
    let url: URL
    var id: URL { url }
}

private struct RequestSafariView: UIViewControllerRepresentable {
    let url: URL

    func makeUIViewController(context: Context) -> SFSafariViewController { SFSafariViewController(url: url) }

    func updateUIViewController(_ controller: SFSafariViewController, context: Context) {}
}

extension JSONValue {
    var hasContent: Bool {
        switch self {
        case .object(let o): !o.isEmpty
        case .array(let a): !a.isEmpty
        case .null: false
        default: true
        }
    }
}

extension Array where Element == String {
    mutating func toggle(_ value: String) {
        if let i = firstIndex(of: value) { remove(at: i) } else { append(value) }
    }
}

/// A unified diff in git's colours: additions green, removals red, hunk headers blue.
struct DiffView: View {
    let path: String?
    let diff: String
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let path {
                Text(path).opFont(.monoSmall).foregroundStyle(c.mutedForeground)
                    .padding(.horizontal, 12).padding(.vertical, 6)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
            }
            ScrollView(.horizontal) {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(diff.split(separator: "\n", omittingEmptySubsequences: false).enumerated()), id: \.offset) { _, line in
                        let (fg, bg) = colours(line)
                        Text(verbatim: line.isEmpty ? " " : String(line))
                            .opFont(.mono).foregroundStyle(fg)
                            .fixedSize(horizontal: true, vertical: true)
                            .padding(.horizontal, 12).padding(.vertical, 1)
                            .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
                            .background(bg)
                    }
                }
                .padding(.vertical, 6)
            }
            .scrollBounceBehavior(.basedOnSize)
        }
        .background(c.code, in: RoundedRectangle(cornerRadius: OPRadius.sm))
        .clipShape(RoundedRectangle(cornerRadius: OPRadius.sm))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Diff\(path.map { " of " + $0 } ?? "")")
        .accessibilityValue(diff)
    }

    private func colours(_ line: Substring) -> (Color, Color) {
        if line.hasPrefix("+++") || line.hasPrefix("---") { return (c.mutedForeground, .clear) }
        if line.hasPrefix("+") { return (c.success, c.success.opacity(0.12)) }
        if line.hasPrefix("-") { return (c.danger, c.danger.opacity(0.12)) }
        if line.hasPrefix("@@") { return (c.info, c.info.opacity(0.08)) }
        return (c.codeForeground, .clear)
    }
}

/// A search result: the site's own favicon, the title, the address; tapping opens it.
struct SearchResultRow: View {
    let title: String?
    let url: String?
    @Environment(\.op) private var c
    @Environment(\.openURL) private var openURL

    private var link: URL? {
        guard let url, let u = URL(string: url), ["http", "https"].contains(u.scheme ?? "") else { return nil }
        return u
    }

    var body: some View {
        Button { if let link { openURL(link) } } label: {
            HStack(alignment: .top, spacing: 8) {
                Favicon(site: link).padding(.top, 1)
                VStack(alignment: .leading, spacing: 0) {
                    Text(title?.isEmpty == false ? title! : (url ?? "")).fontWeight(.semibold)
                        .foregroundStyle(c.foreground).lineLimit(1)
                    if let url {
                        Text(url).opFont(.monoSmall).foregroundStyle(c.faintForeground).lineLimit(1).truncationMode(.middle)
                    }
                }
                Spacer(minLength: 0)
            }
            .opFont(.footnote)
            .frame(minHeight: 32)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(link == nil)
        .contextMenu {
            if let link {
                Button("Open", systemImage: "safari") { openURL(link) }
                Button("Copy link", systemImage: "doc.on.doc") { UIPasteboard.general.url = link }
                ShareLink(item: link)
            }
        }
        .accessibilityLabel("\(title ?? url ?? ""), link")
    }
}

/// Fetched from the site itself rather than a favicon service, so searches aren't shared with a third party.
struct Favicon: View {
    let site: URL?
    @Environment(\.op) private var c

    private var icon: URL? {
        guard let site, let host = site.host() else { return nil }
        return URL(string: "\(site.scheme ?? "https")://\(host)/favicon.ico")
    }

    var body: some View {
        AsyncImage(url: icon) { phase in
            if case .success(let image) = phase {
                image.resizable().interpolation(.high).scaledToFit()
            } else {
                OPIcon.globe.view(size: 12).foregroundStyle(c.faintForeground)
            }
        }
        .frame(width: 14, height: 14)
        .clipShape(RoundedRectangle(cornerRadius: 3))
        .accessibilityHidden(true)
    }
}

/// Under a message: its time, Copy, and Fork from here when the reply offers it.
struct MessageMeta: View {
    let item: SessionItem
    let model: SessionScreenModel
    var onFork: (() -> Void)?
    /// When set, Copy uses this text. Agent messages and wakes copy the body, not the envelope.
    var copyText: String? = nil
    @State private var copied = false
    @Environment(\.op) private var c

    private var time: Date? { Timestamp.parse(item.type == "assistant_message" ? (item.endedAt ?? item.startedAt) : item.startedAt) }

    var body: some View {
        HStack(spacing: 8) {
            glyph(copied ? .check : .symbol("doc.on.doc"), tint: copied ? c.success : c.faintForeground,
                  label: copied ? "Copied" : "Copy the message") {
                UIPasteboard.general.string = copyText ?? item.text("text") ?? ""
                UIImpactFeedbackGenerator(style: .light).impactOccurred()
                UIAccessibility.post(notification: .announcement, argument: "Copied")
                copied = true
                Task { try? await Task.sleep(for: .seconds(1.5)); copied = false }
            }
            if let onFork {
                glyph(.symbol("arrow.triangle.branch"), tint: c.faintForeground, label: "Fork from here", action: onFork)
            }
            if let time {
                Text(time, format: .dateTime.hour(.twoDigits(amPM: .abbreviated)).minute(.twoDigits))
                    .opFont(.monoTiny).foregroundStyle(c.faintForeground)
                    .accessibilityLabel(time.formatted(date: .complete, time: .shortened))
            }
        }
    }

    private func glyph(_ icon: OPIcon, tint: Color, label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            icon.view(size: 12).foregroundStyle(tint)
                .frame(width: 16, height: 16)
                .contentShape(Rectangle().inset(by: -14))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
    }
}

struct ForkSheet: View {
    let hostId: String
    /// Said in the sheet when the fork is made away from the conversation.
    var machine: String?
    var preview = false
    let fork: (_ newSessionId: String, _ title: String) async -> String?
    @State private var name: String
    @State private var selection: TextSelection?
    @State private var forking = false
    @State private var failure: String?
    @State private var height: CGFloat = 140
    @FocusState private var focused: Bool
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c
    @Environment(AppNavigation.self) private var navigation: AppNavigation?

    init(hostId: String, title: String, machine: String? = nil, preview: Bool = false,
         fork: @escaping (_ newSessionId: String, _ title: String) async -> String?) {
        self.hostId = hostId
        self.machine = machine
        self.preview = preview
        self.fork = fork
        _name = State(initialValue: ForkPoints.name(for: title))
    }

    init(item: SessionItem, model: SessionScreenModel, preview: Bool = false) {
        self.init(hostId: model.hostId, title: model.session?.displayTitle ?? "Session", preview: preview) { id, title in
            await model.fork(newSessionId: id, fromItemId: item.id, title: title)
        }
    }

    private var trimmed: String { name.trimmingCharacters(in: .whitespaces) }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text("Fork session").opFont(.bodyStrong).foregroundStyle(c.foreground).accessibilityAddTraits(.isHeader)
                Spacer(minLength: 8)
                OPCloseButton().disabled(forking)
            }
            if let machine {
                Text("A new session with this conversation so far, on \(machine). The original carries on as it is.")
                    .opFont(.footnote).foregroundStyle(c.mutedForeground).fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                TextField("Session name", text: $name, selection: $selection,
                          prompt: Text("Session name").foregroundStyle(c.faintForeground))
                    .opField()
                    .focused($focused)
                    .submitLabel(.go)
                    .onSubmit(submit)
                    .disabled(forking)
                Button(action: submit) {
                    ZStack {
                        Text("Fork").opacity(forking ? 0 : 1)
                        if forking { ProgressView().controlSize(.small) }
                    }
                }
                .opStyle(.accentOutline)
                .disabled(trimmed.isEmpty || forking)
                .keyboardShortcut(.defaultAction)
            }
            if let failure {
                Text(failure).opFont(.footnote).foregroundStyle(c.danger).fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(16)
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = $0 }
        .presentationDetents([.height(height)])
        .interactiveDismissDisabled(forking)
        .onAppear {
            focused = true
            selection = TextSelection(range: name.startIndex..<name.endIndex)
        }
    }

    private func submit() {
        let title = trimmed
        guard !title.isEmpty, !forking else { return }
        forking = true
        failure = nil
        Task {
            let id = "ses_" + UUID().uuidString.lowercased()
            let refusal: String?
            if preview {
                try? await Task.sleep(for: .seconds(1.2))
                refusal = "The machine is not reachable right now."
            } else {
                refusal = await fork(id, title)
            }
            forking = false
            if let refusal {
                failure = refusal
                UINotificationFeedbackGenerator().notificationOccurred(.error)
                focused = true
            } else {
                UINotificationFeedbackGenerator().notificationOccurred(.success)
                dismiss()
                navigation?.open(hostId: hostId, session: id, agent: false)
            }
        }
    }
}

/// JSON shown as a tree, whether it came as an object or as text that parses as one; anything else as code.
struct JSONOrText: View {
    let value: JSONValue

    private var tree: OrderedJSON? {
        if let text = value.stringValue {
            let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
            guard let first = trimmed.first, first == "{" || first == "[" else { return nil }
            return OrderedJSON.parse(trimmed)
        }
        switch value {
        case .object, .array: return OrderedJSON.parse(compactJSON(value))
        default: return nil
        }
    }

    var body: some View {
        if let tree {
            OPJsonTree(value: tree)
        } else {
            CodeBlock(text: value.stringValue ?? compactJSON(value))
        }
    }
}

extension View {
    /// On a scroll view's content: how tall all of it is.
    func readsContent(_ state: Binding<ReadState>?) -> some View {
        onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height in state?.wrappedValue.content = height }
    }

    /// On the scroll view: how much shows, and whether its end has been reached.
    func tracksReading(_ state: Binding<ReadState>?) -> some View {
        onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height in state?.wrappedValue.container = height }
            .onScrollGeometryChange(for: Bool.self) { $0.contentOffset.y + $0.containerSize.height >= $0.contentSize.height - 2 } action: { _, end in
                if end { state?.wrappedValue.reached = true }
            }
    }
}
