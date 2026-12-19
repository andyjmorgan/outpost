import OutpostModel
import OutpostTransport
import SwiftUI
import UIKit

/// The questions named agents filed, and agent notifications, review notes and fired reminders, from every online
/// machine. Read notes stay for seven days unless dismissed; approvals stay in the needs-you strip.
struct InboxScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @State private var filter: InboxFilter = .all
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c

    var body: some View {
        TimelineView(.periodic(from: .now, by: 60)) { context in
            let notes = app.activity.notes, questions = app.activity.questions
            let shown = Inbox.list(notes: notes, questions: questions, filter: filter, now: context.date)
            let (asked, unread) = Inbox.waiting(notes: notes, questions: questions, now: context.date)
            let all = Inbox.list(notes: notes, questions: questions, filter: .all, now: context.date).count
            VStack(spacing: 0) {
                if regular {
                    OPPageHeader(title: "Inbox") { readAll(unread) }
                        .padding(.horizontal, OPSpace.pageWide)
                        .padding(.top, OPSpace.pageWide)
                        .padding(.bottom, 16)
                }
                List {
                    Picker("Show", selection: $filter) {
                        Text(all == 0 ? "All" : "All \(all)").tag(InboxFilter.all)
                        if !questions.isEmpty { Text(asked == 0 ? "Questions" : "Questions \(asked)").tag(InboxFilter.questions) }
                        Text(unread == 0 ? "Unread" : "Unread \(unread)").tag(InboxFilter.unread)
                    }
                    .pickerStyle(.segmented)
                    .labelsHidden()
                    .listRowBackground(Color.clear)
                    .listRowSeparator(.hidden)
                    .listRowInsets(EdgeInsets(top: 4, leading: 16, bottom: 8, trailing: 16))
                    if !app.inboxOn {
                        empty("Inbox is off", hint: "Turn it on in Preferences › Labs.")
                    } else if !app.activity.loaded {
                        empty("Loading…", hint: nil)
                    } else if shown.isEmpty {
                        switch filter {
                        case .all: empty("All caught up", hint: "Questions from your agents, notifications, review notes and reminders show up here. Read messages stay for 7 days.")
                        case .questions: empty("No questions", hint: "A named agent that needs a decision files it here and carries on. Closed questions stay for 7 days.")
                        case .unread: empty("No unread messages", hint: "Read messages stay in All for 7 days unless you dismiss them.")
                        }
                    } else if filter == .all, asked > 0 {
                        Section { rows(shown.filter { if case .question = $0 { true } else { false } }, now: context.date) } header: { heading("Questions") }
                        Section { rows(shown.filter { if case .note = $0 { true } else { false } }, now: context.date) } header: { heading("Notes") }
                    } else {
                        rows(shown, now: context.date)
                    }
                }
                .listStyle(.plain)
                .scrollContentBackground(.hidden)
            }
            .toolbar {
                if !regular { ToolbarItem(placement: .topBarTrailing) { readAll(unread) } }
            }
            .onChange(of: questions.isEmpty) { _, none in if none, filter == .questions { filter = .all } }
        }
    }

    @ViewBuilder private func rows(_ items: [InboxItem], now: Date) -> some View {
        ForEach(items) { item in
            switch item {
            case .question(let entry):
                InboxQuestionRow(entry: entry, row: asker(entry), now: now) {
                    navigation.path.append(.inboxQuestion(hostId: entry.hostId, questionId: entry.question.id))
                }
                .listRowBackground(Color.clear)
                .listRowSeparatorTint(c.border)
                .listRowInsets(EdgeInsets())
            case .note(let entry):
                InboxRow(entry: entry, row: linked(entry), now: now) { open(entry) }
                    .listRowBackground(Color.clear)
                    .listRowSeparatorTint(c.border)
                    .listRowInsets(EdgeInsets())
                    .swipeActions(edge: .leading) {
                        Button(entry.unread ? "Read" : "Unread", systemImage: entry.unread ? "envelope.open" : "envelope.badge") {
                            Task { await app.updateNote(entry, entry.unread ? .read : .unread) }
                        }
                        .tint(c.foreground)
                    }
                    .swipeActions(edge: .trailing) {
                        Button("Dismiss", systemImage: "archivebox") {
                            Task { await app.updateNote(entry, .dismiss) }
                        }
                        .tint(c.foreground)
                    }
            }
        }
    }

    private func heading(_ title: String) -> some View {
        Text(title).opFont(.footnoteMedium).foregroundStyle(c.mutedForeground)
            .padding(.horizontal, 16).padding(.top, 8).padding(.bottom, 4)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(c.background)
            .listRowInsets(EdgeInsets())
    }

    private func readAll(_ unread: Int) -> some View {
        Button("Read all", systemImage: "checkmark.circle") { app.readAllNotes() }
            .disabled(unread == 0)
            .accessibilityLabel("Mark all read")
    }

    private func empty(_ title: String, hint: String?) -> some View {
        OPListEmpty(icon: .symbol("tray"), title: title, hint: hint) { EmptyView() }
            .listRowBackground(Color.clear)
            .listRowSeparator(.hidden)
    }

    private func linked(_ entry: InboxEntry) -> ActivityRow? {
        guard let id = entry.note.sessionId else { return nil }
        return app.activity.rows.first { $0.hostId == entry.hostId && $0.session.id == id }
    }

    private func asker(_ entry: InboxQuestionEntry) -> ActivityRow? {
        app.activity.rows.first { $0.hostId == entry.hostId && $0.session.id == entry.question.sessionId }
    }

    private func open(_ entry: InboxEntry) {
        if entry.unread { Task { await app.updateNote(entry, .read) } }
        navigation.path.append(.inboxNote(hostId: entry.hostId, noteId: entry.note.id))
    }
}

extension InboxEntry {
    func title(_ row: ActivityRow?) -> String {
        let own = note.title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return own.isEmpty ? row?.title ?? (reminder ? "Reminder" : "Agent note") : own
    }
}

struct InboxRow: View {
    let entry: InboxEntry
    let row: ActivityRow?
    let now: Date
    let open: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        let state = row.map { SessionDisplayState($0.session, stale: $0.stale) }
        let preview = Inbox.preview(entry.note.body)
        Button(action: open) {
            HStack(alignment: .top, spacing: 10) {
                Group {
                    if let row {
                        OPSessionIcon(harness: Harness(row.session.harness.rawValue),
                                      agent: row.session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl), iconColor: $0.iconColor) },
                                      size: .inline, dim: !entry.unread && !(state?.live ?? false), working: state?.live ?? false)
                    } else {
                        OPIcon.symbol(entry.reminder ? "bell.badge" : "bell").view(size: 14)
                            .foregroundStyle(c.mutedForeground)
                            .frame(width: 20, height: 28)
                    }
                }
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        if entry.unread {
                            Circle().fill(c.info).frame(width: 6, height: 6).accessibilityHidden(true)
                        }
                        Text(entry.title(row))
                            .opFont(entry.unread ? .bodyStrong : .bodyMedium)
                            .foregroundStyle(entry.unread ? c.foreground : c.mutedForeground)
                            .lineLimit(1)
                        Spacer(minLength: 0)
                        Text(RelativeTime.short(entry.note.createdAt, now: now))
                            .opFont(.monoSmall).foregroundStyle(c.faintForeground).fixedSize()
                    }
                    .frame(minHeight: 28)
                    if !preview.isEmpty {
                        Text(preview).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(2)
                    }
                    Text([entry.reminder ? "Reminder" : "Note", state?.live == true ? "Still working" : entry.machine].joined(separator: " · "))
                        .opFont(.caption).foregroundStyle(c.faintForeground).lineLimit(1)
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
        .accessibilityLabel([entry.unread ? "Unread" : nil, entry.title(row), preview, entry.machine,
                             RelativeTime.long(entry.note.createdAt, now: now)].compactMap { $0 }.joined(separator: ", "))
    }
}

/// One note in full, with a reply that quotes it back to its session.
struct InboxNoteScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    let hostId: String
    let noteId: String
    @State private var reply = ""
    @State private var sending = false
    @State private var kept: InboxEntry?
    @FocusState private var replying: Bool
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c

    private var entry: InboxEntry? {
        app.activity.notes.first { $0.hostId == hostId && $0.note.id == noteId } ?? kept
    }

    private var row: ActivityRow? {
        guard let id = entry?.note.sessionId else { return nil }
        return app.activity.rows.first { $0.hostId == hostId && $0.session.id == id }
    }

    var body: some View {
        Group {
            if let entry {
                content(entry)
            } else {
                OPListEmpty(icon: .symbol("tray"), title: "This note was dismissed") { EmptyView() }
            }
        }
        .navigationTitle("")
        .navigationBarTitleDisplayMode(.inline)
        .onChange(of: app.activity.notes.first { $0.hostId == hostId && $0.note.id == noteId }, initial: true) { _, now in
            if let now { kept = now }
        }
    }

    private func content(_ entry: InboxEntry) -> some View {
        let row = row
        let state = row.map { SessionDisplayState($0.session, stale: $0.stale) }
        let status: (tone: StatusTone, label: String)? = entry.reminder ? (.muted, "Reminder")
            : state.flatMap { $0.label != "Idle" ? ($0.tone, $0.label) : nil }
            ?? (entry.note.kind == .steer ? (.warning, "Needs you") : state.map { ($0.tone, $0.label) })
        let own = entry.note.title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                VStack(alignment: .leading, spacing: 4) {
                    Text(entry.title(row)).opFont(.title3).foregroundStyle(c.foreground)
                        .accessibilityAddTraits(.isHeader)
                    HStack(spacing: 8) {
                        if let row, !own.isEmpty, own != row.title {
                            Text(row.title).opFont(.footnoteMedium).foregroundStyle(c.foreground).lineLimit(1)
                        }
                        if let status {
                            OPStatusPill(tone: OutpostTone(status.tone), label: status.label, live: state?.live ?? false,
                                         medium: status.tone == .muted)
                        }
                        Text("\(entry.machine) · \(RelativeTime.short(entry.note.createdAt))")
                            .opFont(.monoSmall).foregroundStyle(c.mutedForeground).lineLimit(1)
                    }
                }
                MarkdownView(text: entry.note.body)
                    .textSelection(.enabled)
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
        .safeAreaInset(edge: .bottom) {
            if let row, app.inboxAllowed(hostId), row.session.archivedAt == nil { replyBar(entry, row) }
        }
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                if let row {
                    Button("Open session", systemImage: "arrow.up.forward") {
                        navigation.open(hostId: hostId, session: row.session.id, agent: row.session.agent != nil,
                                        requestId: entry.note.requestId ?? row.session.pendingRequest?.id)
                    }
                }
                Button(entry.unread ? "Mark read" : "Keep unread", systemImage: entry.unread ? "envelope.open" : "envelope.badge") {
                    Task { await app.updateNote(entry, entry.unread ? .read : .unread) }
                }
                Button("Dismiss", systemImage: "archivebox") {
                    Task { if await app.updateNote(entry, .dismiss) { navigation.back() } }
                }
            }
        }
    }

    private func replyBar(_ entry: InboxEntry, _ row: ActivityRow) -> some View {
        let quote = Inbox.preview(entry.note.body)
        let ready = !reply.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !sending
        return VStack(alignment: .leading, spacing: 6) {
            if !quote.isEmpty {
                Text(quote).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(2)
                    .padding(.leading, 10)
                    .overlay(alignment: .leading) { Rectangle().fill(c.borderStrong).frame(width: 2) }
            }
            HStack(alignment: .bottom, spacing: 8) {
                TextField("Reply to \(row.title)", text: $reply, axis: .vertical)
                    .opFont(.callout)
                    .lineLimit(1...5)
                    .focused($replying)
                    .frame(minHeight: 28)
                Button { send(entry, row) } label: {
                    OPIcon.arrowUp.view(size: 14)
                }
                .opStyle(.accentOutline, size: .icon)
                .disabled(!ready)
                .accessibilityLabel("Send reply")
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.lg))
        .opBorder(replying ? c.accent : c.borderStrong, radius: OPRadius.lg)
        .frame(maxWidth: 760)
        .padding(.horizontal, regular ? OPSpace.pageWide : OPSpace.gutter)
        .padding(.bottom, 8)
        .frame(maxWidth: .infinity)
        .background(c.background)
    }

    private func send(_ entry: InboxEntry, _ row: ActivityRow) {
        let text = Inbox.reply(note: entry.note.body, reply: reply)
        guard !text.isEmpty, !sending else { return }
        sending = true
        let manager = app.transport.manager, hostId = hostId, toasts = app.toasts
        let commands = SessionCommands(sessionId: row.session.id) { try await manager.connect(hostId) }
        Task {
            defer { sending = false }
            do {
                _ = try await commands.send(text, delivery: .steer)
                reply = ""
                replying = false
                toasts.show(OPToast(id: "inbox-reply-\(entry.id)", kind: .success, title: "Sent to session"))
            } catch {
                toasts.show(OPToast(id: "inbox-reply-\(entry.id)", kind: .error, title: AgentsBackend.refusal(error)))
            }
        }
    }

    /// A path as an agent writes it: absolute, in the home folder, or relative to the session's folder.
    static func image(_ given: String, app: AppModel, hostId: String, cwd: String?) async throws -> UIImage {
        var path = given.replacingOccurrences(of: "^file://", with: "", options: .regularExpression)
        path = path.removingPercentEncoding ?? path
        let home = app.activity.hosts.first { $0.hostId == hostId }?.home
        if path.hasPrefix("~/"), let home { path = home + path.dropFirst() }
        else if !path.hasPrefix("/"), let cwd {
            path = cwd.replacingOccurrences(of: "/+$", with: "", options: .regularExpression) + "/"
                + path.replacingOccurrences(of: "^\\./", with: "", options: .regularExpression)
        }
        let conn = try await app.transport.manager.connect(hostId)
        let file = try await conn.call(HostMethods.filesRead,
                                       FilesReadParams(path: path, maxBytes: 8 << 20, encoding: "base64", allowOutsideHome: true),
                                       timeout: .seconds(60))
        guard file.exists, !file.truncated, let data = Data(base64Encoded: file.content) else { throw CancellationError() }
        if let image = UIImage(data: data) { return image }
        if path.lowercased().hasSuffix(".svg"), let text = String(data: data, encoding: .utf8) {
            return try await DiagramRenderer.shared.rasterize(svg: text).image
        }
        throw CancellationError()
    }
}
