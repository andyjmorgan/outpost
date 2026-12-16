import OutpostModel
import OutpostTransport
import SwiftUI

struct AgentsScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @State private var model: AgentsModel

    init(app: AppModel, navigation: AppNavigation) {
        self.app = app
        self.navigation = navigation
        _model = State(initialValue: AgentsModel(backend: .live(app.transport.manager)))
    }

    private var hosts: [String: ActivityHost] {
        Dictionary(app.activity.hosts.map { ($0.hostId, $0) }) { a, _ in a }
    }

    private var items: [AgentListItem] {
        let hosts = hosts
        return app.activity.rows.filter { $0.session.agent != nil }
            .map { AgentListItem(row: $0, host: hosts[$0.hostId], favorite: app.favorites.contains($0), migration: app.agentMigrationOn, namedSchedules: app.multipleAgentSchedulesOn) }
            .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
    }

    private var homes: [AgentMachine] {
        app.activity.hosts.filter(\.manageAgents).map {
            AgentMachine(id: $0.hostId, name: $0.machine, gemini: $0.gemini, geminiModes: $0.geminiModes,
                         grok: app.grok && $0.grok, grokModes: $0.grokModes, openCodeModes: app.transport.openCodeOn ? $0.openCodeModes : nil,
                         piModes: app.transport.piOn ? $0.piModes : nil, agentHome: app.agentMigrationOn ? $0.agentHome : nil,
                         canCreateFolder: $0.canCreateFolder)
        }
    }

    private var offline: Bool {
        guard let m = app.activity.machines else { return false }
        return m.total > m.online || m.unreachable > 0
    }

    var body: some View {
        AgentsList(items: items, loaded: app.activity.loaded, canCreate: !homes.isEmpty, offline: offline, model: model,
                   onFavorite: { app.setFavorite(!$0.favorite, hostId: $0.hostId, sessionId: $0.sessionId) },
                   onOpen: { item in
                       let row = app.activity.rows.first { $0.hostId == item.hostId && $0.session.id == item.sessionId }
                       navigation.open(hostId: item.hostId, session: item.sessionId, agent: true, requestId: row?.session.pendingRequest?.id)
                   },
                   onEdit: edit,
                   onCreate: {
                       let prefs = app.preferences
                       let defaults = Dictionary(uniqueKeysWithValues: ["claude", "codex", "antigravity", "grok", "opencode", "pi"].compactMap { h in prefs.defaultModel(for: h).map { (h, $0) } })
                       // An agent runs unattended, so it starts in full access, not the sessions' Default permissions.
                       model.create(machines: homes, mode: "full-access", defaultModels: defaults)
                   },
                   onMachines: { navigation.show(.machines) },
                   onCreated: { navigation.open(hostId: $0, session: $1, agent: true) })
    }

    private func edit(_ item: AgentListItem) {
        guard let session = app.activity.rows.first(where: { $0.hostId == item.hostId && $0.session.id == item.sessionId })?.session else { return }
        Task {
            if let refusal = await model.edit(item, session: session) {
                app.toasts.show(OPToast(id: "agents-error", kind: .error, title: refusal))
                UINotificationFeedbackGenerator().notificationOccurred(.error)
            }
        }
    }
}

/// The page apart from where its rows come from, so the gallery can draw it on fixtures.
struct AgentsList: View {
    let items: [AgentListItem]
    let loaded: Bool
    let canCreate: Bool
    let offline: Bool
    @Bindable var model: AgentsModel
    var onFavorite: ((AgentListItem) -> Void)? = nil
    var onOpen: (AgentListItem) -> Void
    var onEdit: (AgentListItem) -> Void
    var onCreate: () -> Void
    var onMachines: () -> Void
    var onCreated: (String, String) -> Void
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c

    private var createDisabled: Bool { !canCreate || model.opening != nil }

    var body: some View {
        PageScroll {
            if regular {
                OPPageHeader(title: "Agents") {
                    Button(action: onCreate) { Label("Create", systemImage: "plus") }
                        .opStyle(.outline).disabled(createDisabled)
                        .accessibilityLabel("Create agent")
                }
            }
            OPPlainList(inset: 72) {
                if items.isEmpty {
                    empty
                } else {
                    ForEach(items) { item in
                        AgentRowView(item: item, opening: model.opening == item.id, locked: model.opening != nil,
                                     favorite: item.favorite,
                                     onOpen: { onOpen(item) }, onEdit: { onEdit(item) }, onDelete: { model.confirming = item },
                                     onFavorite: item.canFavorite ? onFavorite.map { action in { action(item) } } : nil)
                    }
                }
            }
            .padding(.horizontal, -16)
            if offline {
                Text("Agents appear when their home machine is connected.").opFont(.caption).foregroundStyle(c.mutedForeground)
            }
        }
        .toolbar {
            if !regular {
                ToolbarItem(placement: .primaryAction) {
                    Button(action: onCreate) { OPIcon.plus.view(size: 14) }
                        .disabled(createDisabled)
                        .accessibilityLabel("Create agent")
                }
            }
        }
        .sheet(item: $model.editor) { editor in
            AgentEditorSheet(model: editor, onDeleted: {}, onCreated: onCreated)
        }
        .confirmationDialog(model.confirming.map { "Delete \($0.name)?" } ?? "Delete this agent?",
                            isPresented: Binding(get: { model.confirming != nil }, set: { if !$0 { model.confirming = nil } }),
                            titleVisibility: .visible, presenting: model.confirming) { item in
            Button("Delete", role: .destructive) { remove(item) }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text(AgentDeletion.message)
        }
        .alert(model.deleteFailed.map { "Couldn’t delete \($0.item.name)" } ?? "",
               isPresented: Binding(get: { model.deleteFailed != nil }, set: { if !$0 { model.deleteFailed = nil } }),
               presenting: model.deleteFailed) { failed in
            Button("Try Again") { remove(failed.item) }
            Button("Cancel", role: .cancel) {}
        } message: { failed in
            Text(failed.message)
        }
    }

    private func remove(_ item: AgentListItem) {
        Task {
            let done = await model.delete(item)
            UINotificationFeedbackGenerator().notificationOccurred(done ? .success : .error)
        }
    }

    @ViewBuilder private var empty: some View {
        if !loaded {
            OPListEmpty(icon: .bot, title: "Loading agents…") { EmptyView() }
        } else if canCreate {
            OPListEmpty(icon: .bot, title: "No agents yet") {
                Button("Create", action: onCreate).opStyle(.outline, size: .small).disabled(createDisabled)
            }
        } else {
            OPListEmpty(icon: .bot, title: "No available home machine") {
                Button("Manage machines", action: onMachines).opStyle(.outline, size: .small)
            }
        }
    }
}

enum AgentDeletion {
    static let message = "Its profile, standing prompt, schedule and permanent chat are removed from the machine for good. Files it changed stay as they are."
}

struct AgentRowView: View {
    let item: AgentListItem
    @State private var swiping = false
    var opening = false
    var locked = false
    var favorite = false
    var onOpen: () -> Void = {}
    var onEdit: () -> Void = {}
    var onDelete: () -> Void = {}
    var onFavorite: (() -> Void)? = nil
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 0) {
            Button { if !swiping { onOpen() } } label: {
                HStack(spacing: 12) {
                    OPSessionIcon(harness: Harness(item.harness), agent: (item.name, item.iconURL, item.iconColor), size: .row,
                                  working: item.live, count: item.background)
                    VStack(alignment: .leading, spacing: 0) {
                        HStack(spacing: 4) {
                            Text(item.name).opFont(.bodyStrong).foregroundStyle(c.foreground)
                            if favorite { OPIcon.symbol("star.fill").view(size: 9).foregroundStyle(c.mutedForeground) }
                        }
                        Text(item.job).opFont(.caption).foregroundStyle(c.mutedForeground)
                        if !regular { Text(item.machine).opFont(.caption).foregroundStyle(c.faintForeground) }
                    }
                    .lineLimit(1)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    if regular {
                        Text(item.machine).opFont(.body).foregroundStyle(c.mutedForeground).lineLimit(1)
                            .frame(maxWidth: .infinity, alignment: .leading)
                        HarnessName(harness: Harness(item.harness)).frame(width: 112, alignment: .leading)
                    }
                    OPStatusPill(tone: OutpostTone(item.tone), label: item.status, medium: item.tone == .muted)
                        .frame(width: regular ? 104 : nil, alignment: .leading)
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 12)
                .contentShape(Rectangle())
            }
            .buttonStyle(OPRowButtonStyle())
            .accessibilityElement(children: .ignore)
            .accessibilityLabel([item.name, item.job, item.machine, Harness(item.harness).displayName, item.status, favorite ? "Favourite" : ""]
                .filter { !$0.isEmpty }.joined(separator: ", "))
            .accessibilityHint("Opens chat")
            if opening { ProgressView().controlSize(.mini).padding(.trailing, 16) }
        }
        .swipeActions(swipes, swiping: $swiping)
        .contextMenu {
            if let onFavorite {
                Button(favorite ? "Remove favourite" : "Favourite", systemImage: favorite ? "star.fill" : "star", action: onFavorite)
            }
            if item.canEdit {
                Button("Edit", systemImage: "pencil", action: onEdit).disabled(locked)
            }
            if item.deletable {
                Button("Delete", systemImage: "trash", role: .destructive, action: onDelete)
            }
        }
        .accessibilityActions {
            if let onFavorite { Button(favorite ? "Remove favourite" : "Favourite", action: onFavorite) }
            if item.canEdit { Button("Edit", action: onEdit) }
            if item.deletable { Button("Delete", action: onDelete) }
        }
    }
}

extension AgentRowView {
    fileprivate var swipes: [SwipeAction] {
        var actions: [SwipeAction] = []
        if let onFavorite {
            actions.append(SwipeAction(id: "favorite", title: favorite ? "Unfavourite" : "Favourite",
                                       icon: .symbol(favorite ? "star.fill" : "star"), tint: { $0.foreground }, perform: onFavorite))
        }
        if item.canEdit, !locked { actions.append(SwipeAction(id: "edit", title: "Edit", icon: .symbol("pencil"), tint: { $0.accent }, perform: onEdit)) }
        return actions
    }
}

struct HarnessName: View {
    let harness: Harness
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 6) {
            Image(harness.mark).resizable().scaledToFit().frame(width: 14, height: 14)
            Text(harness.displayName).opFont(.footnoteMedium).lineLimit(1)
        }
        .foregroundStyle(c.mutedForeground)
    }
}
