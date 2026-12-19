import OutpostModel
import OutpostTransport
import SwiftUI

extension InboxQuestionEntry {
    func asker(_ row: ActivityRow?) -> String { row?.title ?? question.agentName ?? "Agent" }
}

struct InboxQuestionRow: View {
    let entry: InboxQuestionEntry
    let row: ActivityRow?
    let now: Date
    let open: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        let q = entry.question
        let status = q.status
        let preview = Inbox.preview(q.body ?? "")
        Button(action: open) {
            HStack(alignment: .top, spacing: 10) {
                AskerIcon(row: row, dim: !entry.open)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(q.title)
                            .opFont(entry.open ? .bodyStrong : .bodyMedium)
                            .foregroundStyle(entry.open ? c.foreground : c.mutedForeground)
                            .lineLimit(1)
                        Spacer(minLength: 0)
                        Text(RelativeTime.short(q.askedAt, now: now))
                            .opFont(.monoSmall).foregroundStyle(c.faintForeground).fixedSize()
                    }
                    .frame(minHeight: 28)
                    if !preview.isEmpty {
                        Text(preview).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(2)
                    }
                    HStack(spacing: 6) {
                        OPStatusPill(tone: OutpostTone(status.tone), label: status.label, medium: status.tone == .muted)
                        Text(["", entry.asker(row), q.size].joined(separator: " · ").dropFirst())
                            .opFont(.caption).foregroundStyle(c.faintForeground).lineLimit(1)
                    }
                    .padding(.top, 2)
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
            .contentShape(Rectangle())
        }
        .buttonStyle(OPRowButtonStyle())
        .alignmentGuide(.listRowSeparatorLeading) { _ in 46 }
        .accessibilityElement(children: .combine)
        .accessibilityLabel([status.label, q.title, preview, entry.asker(row), q.size,
                             RelativeTime.long(q.askedAt, now: now)].filter { !$0.isEmpty }.joined(separator: ", "))
    }
}

/// The asking agent's own mark when its chat is known here, else a plain agent tile.
private struct AskerIcon: View {
    let row: ActivityRow?
    var dim = false

    var body: some View {
        if let row {
            let state = SessionDisplayState(row.session, stale: row.stale)
            OPSessionIcon(harness: Harness(row.session.harness.rawValue),
                          agent: row.session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl), iconColor: $0.iconColor) },
                          size: .inline, dim: dim && !state.live, working: state.live)
        } else {
            OPSessionIcon(harness: Harness("claude"), agent: (name: "Agent", iconURL: nil, iconColor: nil), size: .inline, dim: dim)
        }
    }
}

extension OutpostTone {
    init(_ tone: Question.Tone) {
        switch tone {
        case .warning: self = .warning
        case .success: self = .success
        case .muted: self = .muted
        }
    }
}

/// A question a named agent filed: what it needs decided, the options, and Answer. Nothing is sent on a pick, because the
/// agent acts on the answer and it cannot be taken back. A closed question shows what was decided and its history.
struct InboxQuestionScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    let hostId: String
    let questionId: String
    @State private var kept: InboxQuestionEntry?
    @State private var history: [QuestionEvent]?
    @State private var choosingTime = false
    @State private var busy = false
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c

    private var live: InboxQuestionEntry? {
        app.activity.questions.first { $0.hostId == hostId && $0.question.id == questionId }
    }

    private var host: ActivityHost? { app.activity.hosts.first { $0.hostId == hostId } }

    var body: some View {
        Group {
            if let entry = live ?? kept {
                content(entry)
            } else {
                OPListEmpty(icon: .symbol("tray"), title: "This question is gone") { EmptyView() }
            }
        }
        .navigationTitle("")
        .navigationBarTitleDisplayMode(.inline)
        .onChange(of: live, initial: true) { _, now in if let now { kept = now } }
        .task(id: (live ?? kept).map { "\($0.question.state)\n\($0.question.updatedAt)" }) { await loadHistory() }
    }

    private func loadHistory() async {
        guard let entry = live ?? kept, !entry.open || entry.handedTo != nil else { return }
        history = try? await app.activity.readQuestion(hostId: hostId, id: questionId).history
    }

    private func content(_ entry: InboxQuestionEntry) -> some View {
        let q = entry.question
        let row = app.activity.rows.first { $0.hostId == hostId && $0.session.id == q.sessionId }
        let status = q.status
        let canAnswer = host?.answerQuestions ?? false
        let canSnooze = canAnswer && (host?.snoozeQuestions ?? false)
        let delegate = (host?.delegateQuestions ?? false) ? app.questionDelegate : nil
        let answering = entry.open && entry.handedTo == nil
        return ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                VStack(alignment: .leading, spacing: 4) {
                    Text(q.title).opFont(.title3).foregroundStyle(c.foreground).accessibilityAddTraits(.isHeader)
                    HStack(spacing: 8) {
                        Text(entry.asker(row)).opFont(.footnoteMedium).foregroundStyle(c.foreground).lineLimit(1)
                        OPStatusPill(tone: OutpostTone(status.tone), label: status.label, medium: status.tone == .muted)
                        Group {
                            if entry.snoozed, let until = q.snoozedUntil.flatMap(Timestamp.parse) {
                                Text("until \(Reminders.label(until, now: .now))")
                            } else {
                                Text("\(entry.machine) · \(RelativeTime.short(q.askedAt))")
                            }
                        }
                        .opFont(.monoSmall).foregroundStyle(c.mutedForeground).lineLimit(1)
                    }
                }
                if let body = q.body, !body.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    MarkdownView(text: body).textSelection(.enabled)
                }
                if !entry.open {
                    QuestionOutcomeView(question: q, history: history)
                } else if let handed = entry.handedTo {
                    VStack(alignment: .leading, spacing: 12) {
                        Text("\(handed.name) is deciding. Its answer will be marked as \(handed.name)'s, not yours.")
                            .opFont(.callout).foregroundStyle(c.foreground)
                        QuestionHistoryView(history: history)
                    }
                    .hairlineAbove()
                } else if canAnswer {
                    QuestionPanel(question: q) { answer in
                        guard await app.question(entry, { _ = try await $0.answerQuestion(q, answer) }) else { return false }
                        app.toasts.show(OPToast(id: "question-\(entry.id)", kind: .success, title: "Answer sent to \(entry.asker(row))"))
                        navigation.back()
                        return true
                    }
                    .id("\(q.id)/\(q.revision)")
                } else {
                    ReadOnlyOptions(question: q, machine: entry.machine)
                }
            }
            .frame(maxWidth: 760, alignment: .leading)
            .frame(maxWidth: .infinity)
            .padding(.horizontal, regular ? OPSpace.pageWide : OPSpace.gutter)
            .padding(.vertical, 16)
        }
        .scrollDismissesKeyboard(.interactively)
        .environment(\.machineImages, MachineImageLoader { [app, hostId] path in
            try await InboxNoteScreen.image(path, app: app, hostId: hostId, cwd: row?.session.cwd)
        })
        .sheet(isPresented: $choosingTime) {
            ReminderSheet(title: q.title, initial: nil, heading: "Snooze until",
                          outcome: "The question comes back then, with one alert. The agent is not told.", action: "Snooze") {
                snooze(entry, until: $0)
            }
        }
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                if let row {
                    Button("Open chat", systemImage: "arrow.up.forward") {
                        navigation.open(hostId: hostId, session: row.session.id, agent: row.session.agent != nil, requestId: nil)
                    }
                }
                if entry.handedTo != nil, canAnswer {
                    Button("Take back", systemImage: "arrow.uturn.backward") {
                        act { await app.question(entry) { _ = try await $0.delegateQuestion(q.id, to: nil) } }
                    }
                    .disabled(busy)
                }
                if answering, canAnswer {
                    menu(entry, row: row, canSnooze: canSnooze, delegate: QuestionDelegates.canDecide(delegate, q) ? delegate : nil)
                }
            }
        }
    }

    private func menu(_ entry: InboxQuestionEntry, row: ActivityRow?, canSnooze: Bool, delegate: QuestionDelegates.Agent?) -> some View {
        let now = Date()
        let hour = Reminders.inAnHour(now), morning = Reminders.tomorrowMorning(now)
        return Menu {
            if canSnooze {
                Section("Snooze until") {
                    Button { snooze(entry, until: hour) } label: {
                        Label("In an hour", systemImage: "clock")
                        Text(Reminders.label(hour, now: now))
                    }
                    Button { snooze(entry, until: morning) } label: {
                        Label("Tomorrow", systemImage: "sunrise")
                        Text(morning.formatted(.dateTime.hour().minute()))
                    }
                    Button("Custom…", systemImage: "calendar.badge.clock") { choosingTime = true }
                    if entry.snoozed {
                        Button("Bring back now", systemImage: "tray") { snooze(entry, until: nil) }
                    }
                }
            }
            if let delegate {
                Section {
                    Button("Let \(delegate.name) decide", systemImage: "arrowshape.turn.up.right") {
                        act { await app.handOver(entry, to: delegate, asker: entry.asker(row)) }
                    }
                }
            }
            Section {
                Button("Drop question", systemImage: "xmark", role: .destructive) {
                    act {
                        guard await app.question(entry, { _ = try await $0.dropQuestion(entry.question.id) }) else { return false }
                        app.toasts.show(OPToast(id: "question-\(entry.id)", kind: .success, title: "Question dropped"))
                        return true
                    }
                }
            }
        } label: {
            Label("More", systemImage: "ellipsis")
        }
        .menuOrder(.fixed)
        .disabled(busy)
    }

    private func snooze(_ entry: InboxQuestionEntry, until: Date?) {
        act {
            guard await app.question(entry, { _ = try await $0.snoozeQuestion(entry.question.id, until: until) }) else { return false }
            guard let until else { return false }
            app.toasts.show(OPToast(id: "question-\(entry.id)", kind: .success, title: "Snoozed until \(Reminders.label(until, now: .now))"))
            return true
        }
    }

    /// Runs one action at a time; one that settles the question goes back to Inbox.
    private func act(_ run: @escaping () async -> Bool) {
        guard !busy else { return }
        busy = true
        Task {
            let settled = await run()
            busy = false
            if settled { navigation.back() }
        }
    }
}

/// The options, a note and Answer for an open question. A card of several questions is answered whole. The recommended
/// option is marked, never picked for the person.
struct QuestionPanel: View {
    let question: Question
    let send: (InboxAnswer) async -> Bool
    @State private var picked: [String: String] = [:]
    @State private var typed: [String: String] = [:]
    @State private var note = ""
    @State private var sending = false
    @FocusState private var noting: Bool
    @Environment(\.op) private var c

    var body: some View {
        let parts = question.parts
        let answer = Question.answer(parts, picked: picked, typed: typed, note: note)
        let single = parts.count == 1
        VStack(alignment: .leading, spacing: 16) {
            ForEach(parts, id: \.id) { part in
                VStack(alignment: .leading, spacing: 8) {
                    if !single {
                        Text(part.text).opFont(.callout).foregroundStyle(c.foreground)
                    }
                    ForEach(Array(part.options.enumerated()), id: \.element.id) { _, option in
                        OptionRow(option: option, on: picked[part.id] == option.id, recommended: part.recommended == option.id) {
                            picked[part.id] = option.id
                            typed[part.id] = ""
                        }
                        .disabled(sending)
                    }
                    if !single, part.freeText {
                        TextField("Other: your own answer", text: Binding(get: { typed[part.id] ?? "" }, set: { words in
                            typed[part.id] = String(words.prefix(500))
                            if !words.trimmingCharacters(in: .whitespaces).isEmpty { picked[part.id] = nil }
                        }))
                        .opFont(.callout)
                        .padding(.horizontal, 10).frame(minHeight: 36)
                        .opBorder(c.border, radius: OPRadius.md)
                        .disabled(sending)
                    }
                }
            }
            VStack(alignment: .leading, spacing: 8) {
                TextField(single && parts[0].freeText ? "Add a note, or type your own answer" : "Add a note", text: $note, axis: .vertical)
                    .opFont(.callout)
                    .lineLimit(1...5)
                    .focused($noting)
                    .padding(.horizontal, 10).padding(.vertical, 8)
                    .opBorder(noting ? c.accent : c.border, radius: OPRadius.md)
                    .disabled(sending)
                HStack {
                    if let again = question.askAgainAt.flatMap(Timestamp.parse) {
                        Text("Asks again \(Reminders.label(again, now: .now))")
                            .opFont(.caption).foregroundStyle(c.mutedForeground).lineLimit(1)
                    }
                    Spacer(minLength: 8)
                    Button("Answer") {
                        guard let answer, !sending else { return }
                        sending = true
                        Task { if !(await send(answer)) { sending = false } }
                    }
                    .opStyle(.accentOutline)
                    .disabled(answer == nil || sending)
                }
            }
        }
        .hairlineAbove()
    }
}

private struct OptionRow: View {
    let option: QuestionOption
    let on: Bool
    let recommended: Bool
    let pick: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        Button(action: pick) {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: on ? "checkmark.circle" : "circle")
                    .font(.system(size: 15, weight: .regular))
                    .foregroundStyle(on ? c.accent : c.borderStrong)
                    .frame(height: 20)
                VStack(alignment: .leading, spacing: 1) {
                    Text(option.label).opFont(.calloutMedium).foregroundStyle(on ? c.accent : c.foreground)
                    if let description = option.description, !description.isEmpty {
                        Text(description).opFont(.footnote).foregroundStyle(c.mutedForeground)
                    }
                }
                Spacer(minLength: 6)
                if recommended {
                    Text("Recommended").opFont(.caption).foregroundStyle(c.mutedForeground).frame(height: 20)
                }
            }
            .padding(.horizontal, 10).padding(.vertical, 8)
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
            .contentShape(Rectangle())
            .opBorder(on ? c.accent : c.border, radius: OPRadius.md)
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? [.isSelected] : [])
        .accessibilityHint(recommended ? "Recommended" : "")
    }
}

/// The options as a list to read, where this app may not answer on the machine.
private struct ReadOnlyOptions: View {
    let question: Question
    let machine: String
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            ForEach(question.parts, id: \.id) { part in
                VStack(alignment: .leading, spacing: 4) {
                    if !part.text.isEmpty { Text(part.text).opFont(.footnote).foregroundStyle(c.mutedForeground) }
                    ForEach(part.options, id: \.id) { option in
                        HStack(alignment: .firstTextBaseline, spacing: 6) {
                            Text(option.label).opFont(.calloutMedium).foregroundStyle(c.foreground)
                            if part.recommended == option.id { Text("Recommended").opFont(.caption).foregroundStyle(c.mutedForeground) }
                        }
                        if let description = option.description { Text(description).opFont(.footnote).foregroundStyle(c.mutedForeground) }
                    }
                }
            }
            Text("This app can only read on \(machine), or \(machine) needs an Outpost update to take answers here.")
                .opFont(.caption).foregroundStyle(c.mutedForeground)
        }
        .hairlineAbove()
    }
}

/// A closed question: what was decided and by whom, then its history as the machine recorded it.
struct QuestionOutcomeView: View {
    let question: Question
    let history: [QuestionEvent]?
    @Environment(\.op) private var c

    var body: some View {
        let res = question.resolution
        let parts = question.parts
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 4) {
                Text(question.outcome).opFont(.footnoteMedium).foregroundStyle(c.mutedForeground)
                if let closed = question.closedAt {
                    Text("· \(RelativeTime.short(closed))").opFont(.monoSmall).foregroundStyle(c.faintForeground)
                }
            }
            if let option = res?.option { chosen(option.label) }
            ForEach(res?.answers ?? [], id: \.id) { answer in
                VStack(alignment: .leading, spacing: 1) {
                    Text(parts.first { $0.id == answer.id }?.text ?? answer.id).opFont(.footnote).foregroundStyle(c.mutedForeground)
                    if let option = answer.option { chosen(option.label) } else {
                        Text(answer.text ?? "").opFont(.calloutMedium).foregroundStyle(c.foreground)
                    }
                }
            }
            if let text = res?.text, !text.isEmpty {
                Text(text).opFont(.callout).foregroundStyle(c.foreground).textSelection(.enabled)
            }
            QuestionHistoryView(history: history)
        }
        .hairlineAbove()
    }

    private func chosen(_ label: String) -> some View {
        HStack(spacing: 6) {
            Image(systemName: "checkmark").font(.system(size: 12, weight: .semibold)).foregroundStyle(c.success)
            Text(label).opFont(.calloutMedium).foregroundStyle(c.foreground)
        }
    }
}

struct QuestionHistoryView: View {
    let history: [QuestionEvent]?
    @Environment(\.op) private var c

    var body: some View {
        if let history, !history.isEmpty {
            VStack(alignment: .leading, spacing: 4) {
                ForEach(history, id: \.seq) { step in
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(RelativeTime.short(step.at)).opFont(.monoSmall).foregroundStyle(c.faintForeground)
                            .frame(width: 36, alignment: .leading)
                        Text(line(step)).opFont(.caption).foregroundStyle(c.mutedForeground)
                    }
                }
            }
            .padding(.top, 4)
            .accessibilityElement(children: .combine)
            .accessibilityLabel("History")
        }
    }

    private func line(_ step: QuestionEvent) -> AttributedString {
        var out = AttributedString(step.label)
        out.foregroundColor = c.foreground
        var rest = [step.actor]
        if step.type == "answered", let detail = step.detail { rest.append(detail) }
        if let until = step.snoozedUntil { rest.append("until " + Reminders.label(until, now: .now)) }
        for part in rest where !part.isEmpty { out += AttributedString(" · " + part) }
        return out
    }
}

private extension View {
    func hairlineAbove() -> some View {
        modifier(HairlineAbove())
    }
}

private struct HairlineAbove: ViewModifier {
    @Environment(\.op) private var c

    func body(content: Content) -> some View {
        content
            .padding(.top, 14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overlay(alignment: .top) { Rectangle().fill(c.border).frame(height: 1 / UIScreen.main.scale) }
    }
}
