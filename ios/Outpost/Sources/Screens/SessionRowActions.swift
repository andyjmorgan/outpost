import OutpostModel
import OutpostTransport
import SwiftUI

@MainActor
struct SessionRowCommands {
    let app: AppModel
    let row: ActivityRow

    var archived: Bool { row.session.archivedAt != nil }

    var canArchive: Bool {
        row.session.agent == nil && !row.stale && !(row.session.preparation != nil && row.session.status == "starting")
    }

    var canManage: Bool { row.session.agent == nil && !row.stale }

    var idle: Bool { row.session.status == "idle" }

    var canFavorite: Bool {
        row.session.agent != nil && !row.stale && app.activity.hosts.contains { $0.hostId == row.hostId && $0.favoriteAgents }
    }
    var favorite: Bool { app.favorites.contains(row) }

    func toggleFavorite() {
        app.setFavorite(!favorite, hostId: row.hostId, sessionId: row.session.id)
    }

    var canStop: Bool {
        !row.stale && row.session.archivedAt == nil && ["running", "starting", "waiting"].contains(row.session.status)
    }

    var pinned: Bool { app.marks.pinned(row) }
    var flagged: Bool { app.marks.flagged(row) }
    func togglePin() { app.marks.set(row, pinned: !pinned) }
    func toggleFlag() { app.marks.set(row, flagged: !flagged) }

    var canRemind: Bool {
        row.session.agent == nil && !row.stale && app.activity.hosts.contains { $0.hostId == row.hostId && $0.remind }
    }

    /// Only an idle worker session can be unread.
    var canMarkUnread: Bool {
        app.inboxOn && app.inboxAllowed(row.hostId) && !row.stale && row.session.agent == nil
            && row.session.archivedAt == nil && idle
    }
    var unread: Bool { row.session.unreadWorker }
    func toggleUnread() { app.markSession(row, unread: !unread) }

    var canFork: Bool { canArchive && row.session.preparation == nil && !archived }

    func remind(_ at: Date?) {
        let done = at.map { "Reminder set for \($0.formatted(.dateTime.weekday(.abbreviated).hour().minute()))" }
        run("remind", done: done) { try await $0.remind(at: at) }
    }

    func fork(_ newSessionId: String, _ title: String) async -> String? {
        do {
            _ = try await commands.fork(newSessionId: newSessionId, fromItemId: nil, title: title)
            if app.groupsOn { await app.groups.joinSource(hostId: row.hostId, from: row.session.id, to: newSessionId) }
            return nil
        } catch {
            return (error as? RpcError)?.message ?? "The machine is not reachable right now."
        }
    }

    /// Named agents are never put in groups.
    var canGroup: Bool { app.groupsOn && app.groups.loaded && row.session.agent == nil }
    var group: String? { app.groups.group(of: row) }

    func move(to groupId: String?) {
        let groups = app.groups, toasts = app.toasts, row = row
        Task {
            do { try await groups.setMember(row, groupId: groupId) } catch {
                toasts.show(OPToast(id: "group-\(row.id)", kind: .error, title: error.localizedDescription))
            }
        }
    }

    func moveToNewGroup(_ name: String, key: UUID) {
        let groups = app.groups, toasts = app.toasts, row = row
        Task {
            do {
                let group = try await groups.create(name, requestKey: key)
                try await groups.setMember(row, groupId: group.id)
            } catch {
                toasts.show(OPToast(id: "group-\(row.id)", kind: .error, title: error.localizedDescription))
            }
        }
    }

    func archive() { run("archive") { [archived] in try await $0.archive(!archived) } }
    func stop() { run("stop") { try await $0.interrupt() } }
    func delete() { run("delete") { try await $0.delete() } }
    func rename(_ title: String) { run("rename") { try await $0.rename(title) } }

    private var commands: SessionCommands {
        let manager = app.transport.manager, hostId = row.hostId
        return SessionCommands(sessionId: row.session.id) { try await manager.connect(hostId) }
    }

    private func run(_ kind: String, done: String? = nil, _ command: @escaping @Sendable (SessionCommands) async throws -> Int) {
        let toasts = app.toasts, id = row.id, commands = commands
        Task {
            do {
                _ = try await command(commands)
                if let done { toasts.show(OPToast(id: "\(kind)-\(id)", kind: .success, title: done)) }
            } catch {
                let message = (error as? RpcError)?.message ?? "The machine is not reachable right now."
                toasts.show(OPToast(id: "\(kind)-\(id)", kind: .error, title: message))
            }
        }
    }
}

private struct SessionRowMenu: ViewModifier {
    let commands: SessionRowCommands
    let open: () -> Void
    @Binding var deleting: Bool
    @State private var renaming = false
    @State private var newTitle = ""
    @State private var reminding = false
    @State private var forking = false
    @State private var naming: UUID?
    @State private var groupName = ""

    func body(content: Content) -> some View {
        content
            .contextMenu {
                Button("Open", systemImage: "arrow.up.forward.app", action: open)
                if commands.canStop {
                    Button("Stop", systemImage: "stop.circle") { commands.stop() }
                }
                if commands.canFavorite {
                    Button(commands.favorite ? "Remove favourite" : "Favourite",
                           systemImage: commands.favorite ? "star.fill" : "star") { commands.toggleFavorite() }
                }
                if commands.row.session.agent == nil {
                    Section {
                        if commands.canMarkUnread {
                            Button(commands.unread ? "Mark as read" : "Mark as unread",
                                   systemImage: commands.unread ? "envelope.open" : "envelope.badge") { commands.toggleUnread() }
                        }
                        Button(commands.pinned ? "Unpin" : "Pin to top", systemImage: commands.pinned ? "pin.slash" : "pin") { commands.togglePin() }
                        Button(commands.flagged ? "Remove flag" : "Flag", systemImage: commands.flagged ? "flag.slash" : "flag") { commands.toggleFlag() }
                    }
                }
                if commands.canRemind { remindMenu }
                if commands.canGroup { groupMenu }
                if commands.canManage {
                    Section {
                        if commands.canArchive, commands.archived {
                            Button("Reopen", systemImage: "arrow.counterclockwise") { commands.archive() }
                        } else if commands.canArchive, commands.idle {
                            Button("Mark complete", systemImage: "checkmark.circle") { commands.archive() }
                        }
                        if commands.canFork {
                            Button("Fork…", systemImage: "arrow.triangle.branch") { forking = true }
                        }
                        Button("Rename", systemImage: "pencil") {
                            newTitle = commands.row.title
                            renaming = true
                        }
                    }
                    Section {
                        Button("Delete", systemImage: "trash", role: .destructive) { deleting = true }
                    }
                }
            }
            .alert("Rename session", isPresented: $renaming) {
                TextField("Session name", text: $newTitle)
                Button("Cancel", role: .cancel) {}
                Button("Rename") {
                    let title = newTitle.trimmingCharacters(in: .whitespacesAndNewlines)
                    if !title.isEmpty { commands.rename(title) }
                }
                .disabled(newTitle.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
            .alert("New group", isPresented: Binding(get: { naming != nil }, set: { if !$0 { naming = nil } })) {
                TextField("Name", text: $groupName)
                Button("Cancel", role: .cancel) {}
                Button("Create") {
                    if let key = naming, let name = ActivitySections.name(groupName) { commands.moveToNewGroup(name, key: key) }
                }
                .disabled(ActivitySections.name(groupName) == nil)
            }
            .sheet(isPresented: $reminding) {
                ReminderSheet(title: commands.row.title, initial: pendingReminder) { commands.remind($0) }
            }
            .sheet(isPresented: $forking) {
                ForkSheet(hostId: commands.row.hostId, title: commands.row.title, machine: commands.row.machine, fork: commands.fork)
            }
            .alert("Delete this session?", isPresented: $deleting) {
                Button("Cancel", role: .cancel) {}
                Button("Delete", role: .destructive) { commands.delete() }
            } message: {
                Text("Its conversation is removed from the machine for good. Files it changed stay as they are.")
            }
    }
}

extension SessionRowMenu {
    private var pendingReminder: Date? {
        guard let reminder = commands.row.session.reminder, reminder.firedAt == nil else { return nil }
        return Schedules.instant(reminder.at)
    }

    /// Listed in the menu, as Remind me is, so it never runs off a phone's screen.
    @ViewBuilder private var groupMenu: some View {
        let current = commands.group
        Section("Move to group") {
            ForEach(commands.app.groups.byName) { group in
                Button { commands.move(to: group.id) } label: {
                    Label(group.name, systemImage: current == group.id ? "checkmark" : "square.stack")
                }
                .disabled(current == group.id)
            }
            if current != nil {
                Button("No group", systemImage: "rectangle.stack.badge.minus") { commands.move(to: nil) }
            }
            Button("New group…", systemImage: "plus") {
                groupName = ""
                naming = UUID()
            }
        }
    }

    @ViewBuilder private var remindMenu: some View {
        let now = Date()
        let hour = Reminders.inAnHour(now), morning = Reminders.tomorrowMorning(now)
        Section("Remind me") {
            Button { commands.remind(hour) } label: {
                Label("In an hour", systemImage: "clock")
                Text(Reminders.label(hour, now: now))
            }
            Button { commands.remind(morning) } label: {
                Label("Tomorrow", systemImage: "sunrise")
                Text(morning.formatted(.dateTime.hour().minute()))
            }
            Button("Custom…", systemImage: "calendar.badge.clock") { reminding = true }
            if let reminder = commands.row.session.reminder {
                Button { commands.remind(nil) } label: {
                    Label(reminder.firedAt != nil ? "Dismiss reminder" : "Clear reminder", systemImage: "bell.slash")
                    if reminder.firedAt == nil, let at = Schedules.instant(reminder.at) { Text(Reminders.label(at, now: now)) }
                }
            }
        }
    }
}

/// A day and time for a reminder about a session.
struct ReminderSheet: View {
    let title: String
    var heading = "Remind me"
    var outcome = "Your devices are notified; the agent is not woken."
    var action = "Set"
    let set: (Date) -> Void
    @State private var at: Date
    @State private var now = Date()
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    init(title: String, initial: Date?, heading: String = "Remind me",
         outcome: String = "Your devices are notified; the agent is not woken.", action: String = "Set",
         set: @escaping (Date) -> Void) {
        self.title = title
        self.heading = heading
        self.outcome = outcome
        self.action = action
        self.set = set
        let now = Date()
        _at = State(initialValue: initial.flatMap { $0 > now ? $0 : nil } ?? Reminders.tomorrowMorning(now))
    }

    private var valid: Bool { at > Date() }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Picker("Day", selection: day) {
                        Text("Today").tag(0)
                        Text("Tomorrow").tag(1)
                        Text("Next week").tag(7)
                    }
                    .pickerStyle(.segmented)
                    .listRowBackground(c.card)
                    DatePicker("Date", selection: $at, in: now..., displayedComponents: [.date, .hourAndMinute])
                        .listRowBackground(c.card)
                } footer: {
                    Text(valid ? outcome : "Choose a time in the future.")
                        .foregroundStyle(valid ? c.mutedForeground : c.danger)
                }
            }
            .scrollContentBackground(.hidden)
            .background(c.background)
            .navigationTitle(heading)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .principal) {
                    VStack(spacing: 0) {
                        Text(heading).opFont(.bodyStrong)
                        Text(title).opFont(.caption).foregroundStyle(c.mutedForeground).lineLimit(1)
                    }
                }
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(action) { set(at); dismiss() }.disabled(!valid)
                }
            }
        }
        .presentationDetents([.medium, .large])
    }

    /// Which quick day the chosen date falls on, or none; choosing one keeps the time.
    private var day: Binding<Int> {
        Binding(get: {
            let calendar = Calendar.current
            return [0, 1, 7].first { offset in
                calendar.date(byAdding: .day, value: offset, to: now).map { calendar.isDate(at, inSameDayAs: $0) } ?? false
            } ?? -1
        }, set: { offset in
            let calendar = Calendar.current
            guard let target = calendar.date(byAdding: .day, value: offset, to: now) else { return }
            let time = calendar.dateComponents([.hour, .minute], from: at)
            at = calendar.date(bySettingHour: time.hour ?? 9, minute: time.minute ?? 0, second: 0, of: target) ?? at
        })
    }
}

extension View {
    func sessionRowMenu(_ commands: SessionRowCommands, deleting: Binding<Bool>, open: @escaping () -> Void) -> some View {
        modifier(SessionRowMenu(commands: commands, open: open, deleting: deleting))
    }
}
