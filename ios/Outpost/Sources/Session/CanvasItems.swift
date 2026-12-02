import OutpostModel
import OutpostTransport
import SwiftUI

extension SessionItem {
    func text(_ key: String) -> String? { body[key]?.stringValue }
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
            StepRow(item: item, icon: .brain, label: item.status == "running" ? "Thinking" : "Thought",
                    summary: item.text("text").map(firstLine) ?? "", mono: false, open: $open, showsLabel: false) {
                if let text = item.text("text"), !text.isEmpty { ProseText(text: text) }
            }
        case "command":
            let output = item.text("output") ?? ""
            if let git = GitActivity.read(command: item.text("command") ?? "", output: output, status: item.status.rawValue) {
                GitCards(item: item, activities: git, open: $open, onCommit: model.opensCommits ? { model.commit = $0 } : nil)
            } else {
                StepRow(item: item, icon: commandIcon(item.text("command") ?? ""), label: "Ran",
                        summary: item.text("command") ?? "", mono: true, open: $open) {
                    CodeBlock(text: item.text("command") ?? "")
                    if !output.isEmpty { CodeBlock(text: output) } else if item.status != "running" {
                        Text("No output.").opFont(.footnote).foregroundStyle(c.mutedForeground)
                    }
                }
            }
        case "file_change":
            StepRow(item: item, icon: .filePen, label: "Edited", summary: changedPaths, mono: true, open: $open) {
                if case .array(let changes)? = item.body["changes"] {
                    ForEach(Array(changes.enumerated()), id: \.offset) { _, change in
                        if let diff = change["diff"]?.stringValue, !diff.isEmpty {
                            DiffView(path: change["path"]?.stringValue, diff: diff)
                        } else {
                            CodeBlock(text: change["path"]?.stringValue ?? "")
                        }
                    }
                }
            }
        case "web_search":
            StepRow(item: item, icon: .globe, label: "Searched", summary: item.text("query") ?? "", mono: false, open: $open) {
                if case .array(let results)? = item.body["results"] {
                    VStack(alignment: .leading, spacing: 6) {
                        ForEach(Array(results.enumerated()), id: \.offset) { _, result in
                            SearchResultRow(title: result["title"]?.stringValue, url: result["url"]?.stringValue)
                        }
                    }
                }
            }
        case "tool":
            StepRow(item: item, icon: .wrench, label: toolLabel(item.text("name")),
                    summary: toolSummary(item.body["input"]), mono: true, open: $open) {
                if let input = item.body["input"] { JSONOrText(value: input) }
                if let output = item.body["output"], output != .null { JSONOrText(value: output) }
            }
        case "plan":
            StepRow(item: item, icon: .listChecks, label: "Plan", summary: "", mono: false, open: $open, startsOpen: true) {
                ProseText(text: item.text("text") ?? compactJSON(item.body))
            }
        case "request":
            RequestItemView(item: item, model: model)
        case "notice":
            NoticeView(item: item)
        case "compaction":
            CompactionView(item: item)
        case "link": LoginLinkCard(item: item, model: model)
        case "subagent":
            SubagentCard(item: item, children: model.view.state.items.filter { $0.parentItemId == item.id },
                         task: model.session?.backgroundTasks.first { $0.itemId == item.id }, model: model)
        default:
            UnknownView(what: "item type \"\(item.type)\"", value: item.body)
        }
    }

    private var changedPaths: String {
        guard case .array(let changes)? = item.body["changes"] else { return "" }
        return changes.compactMap { $0["path"]?.stringValue }.joined(separator: ", ")
    }

    private func firstLine(_ s: String) -> String {
        s.split(separator: "\n").first.map(String.init) ?? s
    }

    private func commandIcon(_ command: String) -> OPIcon {
        let program = command.split(separator: " ").first.map(String.init) ?? ""
        switch program {
        case "git": return .git
        case "gh": return .github
        case "go": return .go
        case "python", "python3", "pip", "pip3": return .python
        default: return .squareTerminal
        }
    }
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
                MessageMeta(item: item, model: model, fork: false)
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

struct AssistantMessageView: View {
    let item: SessionItem
    let model: SessionScreenModel
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            MarkdownView(text: item.text("text") ?? "", streaming: item.status == "running")
            if item.status == "running" {
                RoundedRectangle(cornerRadius: 1).fill(c.accent).frame(width: 6, height: 14).pulsing()
            } else if item.status == "interrupted" {
                Text("Stopped before it finished.").opFont(.footnote).foregroundStyle(c.mutedForeground)
            }
            if item.status != "running" {
                MessageMeta(item: item, model: model, fork: ForkPoints.of(model.view.state).contains(item.id))
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .contextMenu {
            Button("Copy", systemImage: "doc.on.doc") { UIPasteboard.general.string = item.text("text") }
            ShareLink(item: item.text("text") ?? "")
        }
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
    let icon: OPIcon
    let label: String
    let summary: String
    let mono: Bool
    @Binding var open: Set<String>
    var startsOpen = false
    var showsLabel = true
    @ViewBuilder var detail: Detail
    @Environment(\.op) private var c

    var body: some View {
        let failed = item.status == "failed"
        let expanded = open.contains(item.id) != startsOpen
        VStack(alignment: .leading, spacing: 0) {
            Button {
                withAnimation(.easeInOut(duration: 0.15)) {
                    if open.contains(item.id) { open.remove(item.id) } else { open.insert(item.id) }
                }
            } label: {
                HStack(spacing: 8) {
                    icon.view(size: 14).foregroundStyle(failed ? c.danger : c.faintForeground)
                    if showsLabel {
                        Text(label).opFont(.footnoteMedium).foregroundStyle(failed ? c.danger : c.foreground)
                            .lineLimit(1).layoutPriority(1)
                    }
                    Text(summary).opFont(mono ? .monoCode : .footnote).foregroundStyle(c.mutedForeground)
                        .lineLimit(1).truncationMode(.tail)
                    Spacer(minLength: 0)
                    StateWord(status: item.status.rawValue)
                    OPIcon.chevronRight.view(size: 12).foregroundStyle(c.faintForeground)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                }
                .padding(.vertical, 4)
                .padding(.horizontal, 6)
                .frame(minHeight: 24)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .padding(.horizontal, -6)
            .accessibilityLabel([label, summary, StateWord.word(item.status.rawValue)].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", "))
            .accessibilityValue(expanded ? "expanded" : "collapsed")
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

struct StateWord: View {
    let status: String
    @Environment(\.op) private var c
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var spin = false

    static func word(_ status: String) -> String? {
        switch status {
        case "running": "Running"
        case "waiting": "Waiting"
        case "failed": "Failed"
        case "interrupted": "Stopped"
        case "declined": "Denied"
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
        case "waiting", "failed", "interrupted", "declined":
            Text(Self.word(status) ?? "").opFont(.footnoteStrong)
                .foregroundStyle(status == "waiting" ? c.warning : status == "failed" ? c.danger : c.mutedForeground)
        default:
            EmptyView()
        }
    }
}

struct CodeBlock: View {
    let text: String
    @Environment(\.op) private var c

    var body: some View {
        ScrollView(.vertical) {
            Text(verbatim: text).opFont(.monoCode).foregroundStyle(c.codeForeground)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.vertical, 8).padding(.horizontal, 10)
        }
        .frame(maxHeight: 320)
        .fixedSize(horizontal: false, vertical: true)
        .background(c.code, in: RoundedRectangle(cornerRadius: OPRadius.sm))
        .contextMenu { Button("Copy", systemImage: "doc.on.doc") { UIPasteboard.general.string = text } }
    }
}

struct NoticeView: View {
    let item: SessionItem
    @Environment(\.op) private var c

    var body: some View {
        Text(verbatim: item.text("text") ?? item.text("message") ?? "")
            .opFont(.footnote).foregroundStyle(item.text("tone") == "danger" ? c.danger : c.mutedForeground)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}

struct CompactionView: View {
    let item: SessionItem
    @Environment(\.op) private var c

    var body: some View {
        let label = switch item.status {
        case "running": "Compacting the conversation"
        case "completed": "Earlier turns summarised"
        default: "The conversation was not compacted"
        }
        HStack(spacing: 8) {
            Rectangle().fill(c.border).frame(height: 1)
            Text(label).opFont(.footnote).foregroundStyle(c.faintForeground).fixedSize()
            Rectangle().fill(c.border).frame(height: 1)
        }
    }
}

/// What a newer host sends that this build can't draw: shown as data, never a crash.
struct UnknownView: View {
    let what: String
    let value: JSONValue
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text("This app can’t show \(what) yet.").opFont(.footnote).foregroundStyle(c.mutedForeground)
            if let tree = OrderedJSON.parse(compactJSON(value)) { OPJsonTree(value: tree) }
        }
    }
}

// MARK: - Requests

struct RequestItemView: View {
    let item: SessionItem
    let model: SessionScreenModel

    var body: some View {
        if let id = item.text("requestId"), let request = model.view.state.requests[id] {
            if request.status == "pending" && model.pinnedRequest?.id == request.id {
                WaitingMarker(request: request)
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
        case "plan": return decision == "accept" ? "Plan approved" : "Kept planning"
        default:
            if request.kind == "elicitation", request.detail["url"]?.stringValue != nil {
                return ["accept": "Acknowledged", "decline": "Declined", "cancel": "Cancelled"][decision] ?? "Answered"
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
    @State private var picked: [String: [String]] = [:]
    @State private var typed: [String: String] = [:]
    @State private var tab = 0
    @State private var chatting = false
    @State private var chat = ""
    @FocusState private var chatFocused: Bool
    @Environment(\.op) private var c
    @Environment(\.layoutIsRegular) private var regular

    private var resolved: Bool { request.status != "pending" }

    /// Declining with a note reaches the agent as the user's words; only offered where the harness lists decline.
    private var canChat: Bool {
        request.kind == "question" && request.answer == "live" && request.options.contains { $0.decision == "decline" }
    }

    var body: some View {
        let sent = model.answering.contains(request.id) || resolved
        VStack(alignment: .leading, spacing: 0) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                RequestIcon.of(request.kind).view(size: 14).foregroundStyle(resolved ? c.faintForeground : c.warning)
                Text(request.title).opFont(.bodyStrong).foregroundStyle(c.foreground)
                    .accessibilityAddTraits(.isHeader)
                Spacer(minLength: 0)
                if pinned && pendingCount > 1 {
                    Text("1 of \(pendingCount)").opFont(.micro).monospacedDigit().foregroundStyle(c.warning)
                        .padding(.horizontal, 6).padding(.vertical, 1)
                        .background(c.warning.opacity(0.15), in: Capsule())
                }
            }
            if let command = request.detail["command"]?.stringValue {
                CodeBlock(text: command).padding(.top, 12)
            }
            if case .array(let paths)? = request.detail["paths"] {
                Text(paths.compactMap(\.stringValue).joined(separator: "\n")).opFont(.mono).foregroundStyle(c.foreground)
                    .padding(.top, 12)
            }
            if let message = request.detail["message"]?.stringValue {
                Text(message).opFont(.footnote).foregroundStyle(c.foreground).padding(.top, 8)
            }
            if request.kind == "plan", let plan = request.detail["plan"]?.stringValue {
                ScrollView { MarkdownView(text: plan).padding(12) }
                    .frame(maxHeight: 240)
                    .fixedSize(horizontal: false, vertical: true)
                    .background(c.background, in: RoundedRectangle(cornerRadius: OPRadius.sm))
                    .opBorder(c.border, radius: OPRadius.sm)
                    .padding(.top, 12)
            }
            if request.kind == "elicitation", let link = request.detail["url"]?.stringValue, let url = URL(string: link) {
                Link(destination: url) {
                    HStack(spacing: 6) {
                        Text(link).opFont(.mono).lineLimit(1).truncationMode(.middle)
                        Spacer(minLength: 0)
                        OPIcon.symbol("arrow.up.right.square").view(size: 14)
                    }
                    .foregroundStyle(c.accent)
                }
                .padding(.top, 12)
            }
            if request.kind == "tool", let input = request.detail["input"], request.detail["command"] == nil {
                JSONOrText(value: input).padding(.top, 12)
            }
            if wizard {
                wizardTabs.padding(.top, 12)
                if tab < request.questions.count {
                    questionBlock(request.questions[tab], sent: sent).padding(.top, 12)
                        .id(request.questions[tab].id)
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
            buttons(sent: sent).padding(.top, 12)
            if resolved, let note = request.resolution?.feedback, !note.isEmpty {
                Text(note).opFont(.footnote).foregroundStyle(c.mutedForeground).padding(.top, 6)
            } else if !resolved, canChat, canAct {
                chatAbout(sent: sent).padding(.top, 10)
            }
        }
        .padding(12)
        .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.md))
        .opBorder(c.border, radius: OPRadius.md)
        .accessibilityElement(children: .contain)
        .onAppear { if resolved, picked.isEmpty, typed.isEmpty { fillFromResolution() } }
    }

    private var wizard: Bool { request.questions.count >= 2 && !resolved }

    private var hints: Bool { pinned && HardwareKeyboard.shared.connected }

    private func key(for option: SessionRequestOption) -> Character? {
        guard pinned, request.kind != "question" else { return nil }
        if option.decision == "accept" {
            return request.kind == "elicitation" && request.detail["url"]?.stringValue != nil ? nil : "y"
        }
        let refusal = request.options.contains { $0.decision == "decline" } ? "decline" : "cancel"
        return option.decision == refusal ? "n" : nil
    }

    private var canAct: Bool { model.canSteer || preview }

    /// A resolved card shows what was chosen: labels become picks, anything else the typed answer.
    private func fillFromResolution() {
        for q in request.questions {
            let values = request.resolution?.answers?[q.id] ?? []
            let labels = Set(q.options.map(\.label))
            picked[q.id] = values.filter { labels.contains($0) }
            typed[q.id] = values.filter { !labels.contains($0) }.joined(separator: ", ")
        }
    }

    private func answer(_ decision: String, _ answers: [String: [String]]?) {
        guard !preview else { return }
        Task { await model.answer(request, decision: decision, answers: answers) }
    }

    @ViewBuilder private func chatAbout(sent: Bool) -> some View {
        if chatting {
            HStack(spacing: 6) {
                TextField("", text: $chat, prompt: Text("Chat about this").foregroundStyle(c.faintForeground), axis: .vertical)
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
                chatting = true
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
        let text = chat.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty, !preview else { return }
        Task { await model.answer(request, decision: "decline", feedback: text) }
    }

    private func next() {
        withAnimation(.easeInOut(duration: 0.15)) { tab = min(tab + 1, request.questions.count) }
    }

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
            .onChange(of: tab) { _, t in withAnimation { proxy.scrollTo(t, anchor: .center) } }
        }
        .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
        .padding(.horizontal, -4)
    }

    private func tabButton(_ title: String, index: Int, answered: Bool) -> some View {
        let selected = tab == index
        return Button {
            withAnimation(.easeInOut(duration: 0.15)) { tab = index }
        } label: {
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
                Button {
                    withAnimation(.easeInOut(duration: 0.15)) { tab = index }
                } label: {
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

    private var answers: [String: [String]] {
        Dictionary(uniqueKeysWithValues: request.questions.map {
            ($0.id, QuestionAnswer.values($0, picked: picked[$0.id] ?? [], typed: typed[$0.id] ?? ""))
        })
    }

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
            }
            .accessibilityElement(children: .combine)
        } else if request.answer == "message" {
            Text("Reply with a message below to answer.").opFont(.footnote).foregroundStyle(c.mutedForeground)
        } else if request.answer == "none" {
            Text("This can only be answered on the machine.").opFont(.footnote).foregroundStyle(c.mutedForeground)
        } else {
            VStack(alignment: .leading, spacing: 8) {
                if !canAct {
                    Text("This device can only view this session.").opFont(.footnote).foregroundStyle(c.mutedForeground)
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
        ForEach(request.options.reversed().filter { !wizard || $0.decision != "accept" || tab == request.questions.count },
                id: \.decision) { option in
            let isAccept = option.decision == "accept"
            let blocked = isAccept && !request.questions.isEmpty && !QuestionAnswer.complete(request.questions, answers)
            let shortcut = key(for: option)
            Button {
                UIImpactFeedbackGenerator(style: .light).impactOccurred()
                answer(option.decision, isAccept ? answers : nil)
            } label: {
                HStack(spacing: 8) {
                    Text(option.decision == "cancel" && option.label == "Deny and stop" ? "Stop"
                         : request.kind == "elicitation" && isAccept && request.detail["url"]?.stringValue != nil ? "Done"
                         : wizard && isAccept ? "Submit" : option.label)
                        .lineLimit(1).fixedSize(horizontal: !stacked, vertical: false)
                    if hints, let shortcut { KeyHint(key: String(shortcut).uppercased()) }
                }
                .frame(maxWidth: stacked ? .infinity : nil)
            }
            .opStyle(isAccept || option.decision == "accept_session" ? .accentOutline
                     : option.decision == "cancel" ? .dangerOutline : .outline, size: .small)
            .disabled(sent || !canAct || blocked)
            .accessibilityHint(option.warning ?? "")
            .keyboardShortcut(shortcut.map { KeyboardShortcut(KeyEquivalent($0), modifiers: []) })
        }
    }

    @ViewBuilder private func questionBlock(_ q: SessionQuestion, sent: Bool) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            if let header = q.header, !header.isEmpty, !wizard {
                Text(header).opFont(.caption2).fontWeight(.semibold).foregroundStyle(c.mutedForeground)
                    .padding(.horizontal, 6).padding(.vertical, 2)
                    .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.sm))
            }
            Text(q.text).opFont(.footnoteMedium).foregroundStyle(c.foreground)
                .fixedSize(horizontal: false, vertical: true)
            if q.multi { Text("Choose any that apply.").opFont(.footnote).foregroundStyle(c.mutedForeground) }
            VStack(spacing: 6) {
                let numbered = pinned && !q.multi && (wizard || request.questions.count == 1)
                ForEach(Array(q.options.enumerated()), id: \.element.label) { index, option in
                    let on = (picked[q.id] ?? []).contains(option.label)
                    let digit: Character? = numbered && index < 9 ? Character(String(index + 1)) : nil
                    Button {
                        UISelectionFeedbackGenerator().selectionChanged()
                        if q.multi {
                            picked[q.id, default: []].toggle(option.label)
                        } else {
                            picked[q.id] = [option.label]
                            typed[q.id] = ""
                            // A lone single-select answers on tap, as the web does: the fastest path on a phone.
                            if request.questions.count == 1 {
                                answer("accept", answers)
                            } else {
                                next()
                            }
                        }
                    } label: {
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
                    .disabled(sent || !canAct)
                    .keyboardShortcut(digit.map { KeyboardShortcut(KeyEquivalent($0), modifiers: []) })
                    .accessibilityValue(on ? "selected" : "not selected")
                }
            }
            if q.freeText {
                TextField("", text: Binding(get: { typed[q.id] ?? "" }, set: { text in
                    typed[q.id] = text
                    if !q.multi, !text.trimmingCharacters(in: .whitespaces).isEmpty { picked[q.id] = [] }
                }), prompt: Text(q.options.isEmpty ? "Type an answer" : "Other: type your own answer").foregroundStyle(c.faintForeground))
                .opField()
                .submitLabel(request.questions.count == 1 ? .send : .next)
                .onSubmit {
                    guard !(answers[q.id] ?? []).isEmpty else { return }
                    if wizard { next() } else {
                        answer("accept", answers)
                    }
                }
                .accessibilityLabel("Your own answer: \(q.text)")
                .disabled(sent || !canAct)
            }
        }
    }
}

extension Array where Element == String {
    mutating func toggle(_ value: String) {
        if let i = firstIndex(of: value) { remove(at: i) } else { append(value) }
    }
}

/// MCP tools arrive as mcp__<server>__<tool> and read as "server · tool".
func toolLabel(_ name: String?) -> String {
    guard let name else { return "Tool" }
    let parts = name.components(separatedBy: "__")
    if parts.count >= 3, parts[0] == "mcp" { return parts[1] + " · " + parts[2...].joined(separator: "__") }
    return name
}

/// A tool row's summary is the input's most telling field; raw JSON only when it has none of them.
func toolSummary(_ input: JSONValue?) -> String {
    guard let input else { return "" }
    for key in ["file_path", "path", "pattern", "url", "query", "description"] {
        if let value = input[key]?.stringValue, !value.isEmpty { return value }
    }
    return compactJSON(input)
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
    let fork: Bool
    var preview = false
    @State private var copied = false
    @State private var naming = false
    @State private var name = ""
    @State private var forking = false
    @Environment(\.op) private var c
    @Environment(AppNavigation.self) private var navigation: AppNavigation?

    private var time: Date? { Timestamp.parse(item.type == "assistant_message" ? (item.endedAt ?? item.startedAt) : item.startedAt) }

    var body: some View {
        HStack(spacing: 8) {
            if let time {
                Text(time, format: .dateTime.hour(.twoDigits(amPM: .abbreviated)).minute(.twoDigits))
                    .opFont(.monoTiny).foregroundStyle(c.faintForeground)
                    .accessibilityLabel(time.formatted(date: .complete, time: .shortened))
            }
            glyph(copied ? .check : .symbol("doc.on.doc"), tint: copied ? c.success : c.faintForeground,
                  label: copied ? "Copied" : "Copy the message") {
                UIPasteboard.general.string = item.text("text") ?? ""
                UIImpactFeedbackGenerator(style: .light).impactOccurred()
                UIAccessibility.post(notification: .announcement, argument: "Copied")
                copied = true
                Task { try? await Task.sleep(for: .seconds(1.5)); copied = false }
            }
            if fork && (model.canSteer || preview) {
                glyph(.symbol("arrow.triangle.branch"), tint: c.faintForeground, label: "Fork from here") {
                    name = ForkPoints.name(for: model.session?.displayTitle ?? "Session")
                    naming = true
                }
            }
        }
        .alert("Fork session", isPresented: $naming) {
            TextField("Session name", text: $name)
            Button("Cancel", role: .cancel) {}
            Button("Fork") { if !preview { Task { await startFork() } } }
                .disabled(name.trimmingCharacters(in: .whitespaces).isEmpty || forking)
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

    private func startFork() async {
        forking = true
        defer { forking = false }
        let id = "ses_" + UUID().uuidString.lowercased()
        if await model.fork(newSessionId: id, fromItemId: item.id, title: name.trimmingCharacters(in: .whitespaces)) {
            navigation?.open(hostId: model.hostId, session: id, agent: false)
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
