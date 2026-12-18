import OutpostModel
import OutpostTransport
import SwiftUI

struct SessionScreen: View {
    let app: AppModel
    let hostId: String
    let sessionId: String
    var requestId: String? = nil
    @State private var model: SessionScreenModel?

    var body: some View {
        Group {
            if let model {
                SessionContent(app: app, model: model)
                    .environment(\.machineImages, MachineImageLoader { [weak model] path in
                        guard let model else { throw CancellationError() }
                        return try await model.loadImage(path)
                    })
            } else {
                ProgressView()
            }
        }
        .onAppear {
            if model == nil {
                let m = SessionScreenModel(hostId: hostId, sessionId: sessionId, manager: app.transport.manager)
                m.linkedRequestId = requestId
                m.forked = { [app, hostId, sessionId] id in
                    if app.groupsOn { await app.groups.joinSource(hostId: hostId, from: sessionId, to: id) }
                }
                model = m
                m.start()
            }
        }
        .onDisappear { model?.stop() }
        .onChange(of: requestId) { _, id in model?.linkedRequestId = id }
    }
}

private struct RequestAgent: Identifiable {
    let item: SessionItem
    var id: String { item.id }
}

private struct SessionContent: View {
    let app: AppModel
    @Bindable var model: SessionScreenModel
    @State private var open: Set<String> = []
    @State private var pinnedToBottom = true
    @State private var reading: ConversationReading?
    @State private var restoredAt: Date?
    @Environment(\.scenePhase) private var scenePhase
    @State private var sent = 0
    @State private var userScrolling = false
    @State private var pinnedCollapsed = false
    @State private var showsJump = false
    @State private var renaming = false
    @State private var newTitle = ""
    @State private var deleting = false
    @State private var panes: SessionPanes?
    @State private var pane: SessionPanes.Pane?
    @State private var composerPanel = false
    @State private var choosingPhotos = false
    @State private var toTop = 0
    @State private var toLatest = 0
    @State private var focusedOnce = false
    @State private var editingAgent = false
    @State private var rowWidth: CGFloat = 0
    @State private var headerHeight: CGFloat = 0
    @State private var child: String?
    @State private var requestChild: RequestAgent?
    @State private var focusedRequest: String?
    @State private var lookupRequest: String?
    @State private var requestPages = Set<Int>()
    @State private var filesStamp = 0
    @SceneStorage("outpost.sidePane.open") private var paneOpen = true
    @SceneStorage("outpost.sidePane.tab") private var paneTab: SideTab = .details
    @SceneStorage("outpost.sidePane.width") private var paneWidth = SidePaneSize.standard
    @State private var shell: TerminalSession?
    @State private var showsTerminal = false
    @State private var canTerminal = false
    /// Kept unread during this visit, so reading the end doesn't mark it read again.
    @State private var keptUnread = false
    @State private var markingRead: Int?
    private var quiet: Bool { app.preferences.quiet }
    @Environment(AppNavigation.self) private var navigation: AppNavigation?
    @Environment(Auth.self) private var auth: Auth?

    private var canManage: Bool { model.canSteer && model.session?.agent == nil }
    private var agent: AgentListItem? { AgentListItem(app: app, hostId: model.hostId, session: model.session) }

    private var sessionMenu: some View {
        Menu {
            if !showsPane {
                Section {
                    Button("Details", systemImage: "gauge.with.dots.needle.33percent") { pane = .details }
                    if panes?.git?.isRepo == true {
                        Button("Changes", systemImage: "plus.forwardslash.minus") { pane = .changes }
                    }
                    if isConnected {
                        Button("Files", systemImage: "folder") { pane = .files }
                    }
                    if canTerminal {
                        Button("Terminal", systemImage: "apple.terminal") { present(.terminal) }
                    }
                }
            }
            if let agent, agent.canFavorite {
                Button(agent.favorite ? "Remove favourite" : "Favourite", systemImage: agent.favorite ? "star.fill" : "star") {
                    app.setFavorite(!agent.favorite, hostId: agent.hostId, sessionId: agent.sessionId)
                }
            }
            Button(quiet ? "Show every step" : "Fold the steps",
                   systemImage: quiet ? "list.bullet.indent" : "list.bullet") {
                let next = !quiet
                Task { try? await app.preferences.save(["quiet": .bool(next)]) }
            }
            if model.canSteer, model.capabilities.contains("session.reload"), model.session?.preparation == nil {
                Button(model.reloading ? "Reloading…" : "Reload harness", systemImage: "arrow.clockwise") {
                    Task {
                        if await model.reloadHarness() {
                            app.toasts.show(OPToast(id: "harness-reloaded", kind: .success, title: "Harness reloaded"))
                        }
                    }
                }
                .disabled(model.reloading)
            }
            if let agent, agent.canEdit {
                Button("Edit agent", systemImage: "pencil") { editingAgent = true }
            }
            if let row, SessionRowCommands(app: app, row: row).canMarkUnread {
                Button(row.session.unreadWorker ? "Keep unread" : "Mark as unread", systemImage: "envelope.badge") {
                    keptUnread = true
                    if !row.session.unreadWorker { app.markSession(row, unread: true) }
                }
            }
            if canManage {
                Section {
                    Button("Rename", systemImage: "pencil") { startRename() }
                    if model.session?.archivedAt != nil {
                        Button("Reopen", systemImage: "arrow.uturn.backward") { toggleArchive() }
                    } else {
                        Button("Mark complete", systemImage: "checkmark.circle") { toggleArchive() }
                    }
                }
                Section {
                    Button("Delete", systemImage: "trash", role: .destructive) { deleting = true }
                }
            }
        } label: {
            Group {
                if model.reloading {
                    ProgressView().controlSize(.small)
                } else {
                    OPIcon.symbol("ellipsis").view(size: 14).foregroundStyle(c.mutedForeground)
                }
            }
            .frame(width: 28, height: 28)
            .contentShape(Rectangle())
        }
        .accessibilityLabel(model.reloading ? "Reloading harness…" : "Session menu")
    }
    @State private var showsAgents = false
    @State private var agentsTab: SideTab = .agents

    private var work: SessionWork {
        SessionWork(items: model.view.state.items, background: model.session?.backgroundTasks ?? [], recent: model.recentTasks)
    }

    private func children(of agent: SessionItem) -> [SessionItem] {
        model.view.state.items.filter { $0.parentItemId == agent.id }
    }
    @State private var composerFocused = false
    @Environment(\.op) private var c
    @Environment(\.layoutIsRegular) private var regular

    private var row: ActivityRow? {
        app.activity.rows.first { $0.hostId == model.hostId && $0.session.id == model.sessionId }
    }

    /// Senders this phone can see, so a message can draw that session's own icon.
    private var agentSenders: [String: AgentSender] {
        var out: [String: AgentSender] = [:]
        out.reserveCapacity(app.activity.rows.count)
        for row in app.activity.rows where out[row.session.id] == nil {
            let icon = row.session.agent?.iconUrl.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            out[row.session.id] = AgentSender(
                name: row.title,
                iconURL: URL(string: icon),
                iconColor: row.session.agent?.iconColor,
                named: row.session.agent != nil,
                harness: row.session.harness.rawValue
            )
        }
        return out
    }

    private var isConnected: Bool {
        if case .ready = model.connection { return true }
        return false
    }

    private var title: String {
        model.session?.displayTitle ?? row?.title ?? "Session"
    }

    var body: some View {
        HStack(spacing: 0) {
            column
            if showsPane, let panes, let session = model.session { sidePane(panes: panes, session: session) }
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { rowWidth = $0 }
        .onChange(of: terminalScope, initial: true) { _, allowed in if allowed { canTerminal = true } }
        .onChange(of: onScreen) { _, shown in
            guard !shown, let open = shell else { return }
            open.close()
            shell = nil
            showsTerminal = false
        }
        .fullScreenCover(isPresented: $showsTerminal) {
            if let shell, let session = model.session {
                SessionTerminalCover(session: shell, title: title) { self.shell = newShell(session) }
            }
        }
        .environment(\.openSubagent, showsPane ? SubagentOpener { id in
            child = id
            show(.agents)
        } : nil)
        .environment(\.agentSenders, agentSenders)
        .sheet(item: $requestChild, onDismiss: { model.linkedRequestId = nil }) { agent in
            let item = agent.item
            NavigationStack {
                ChildCanvas(item: model.view.state.items.first { $0.id == item.id } ?? item,
                            children: children(of: item), task: work.task(for: item), model: model,
                            focusRequest: model.linkedRequestId)
                    .toolbar { ToolbarItem(placement: .cancellationAction) { OPCloseButton { requestChild = nil } } }
            }
        }
        .onChange(of: requestLookup, initial: true) { focusLinkedRequest() }
    }

    private var column: some View {
        VStack(spacing: 0) {
            HeldPreparation(prep: model.session?.preparation) { shown in
                if let prep = shown {
                    WorktreeSetup(prep: prep, model: model, connected: isConnected)
                        .transition(.opacity)
                } else {
                    if regular { header }
                    refusal
                    conversation
                }
            }
        }
        .animation(.easeInOut(duration: 0.2), value: model.session?.preparation == nil)
        .onChange(of: model.detailsAsked) { _, asked in
            if asked { present(.details); model.detailsAsked = false }
        }
        .onChange(of: model.session?.reminder?.firedAt, initial: true) { model.clearFiredReminder() }
        .onChange(of: model.canSteer) { model.clearFiredReminder() }
        .onChange(of: model.session?.status) { _, status in
            if status == "failed" { UINotificationFeedbackGenerator().notificationOccurred(.error) }
        }
        .onChange(of: model.session?.preparation == nil) { was, cleared in
            if cleared, !was { UINotificationFeedbackGenerator().notificationOccurred(.success) }
        }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            if model.session?.preparation == nil {
            VStack(spacing: 0) {
                if let pinned = model.pinnedRequest {
                    RequestCard(request: pinned, model: model, pinned: true,
                                pendingCount: model.view.state.pendingRequests.count,
                                collapsed: pinnedCollapsed, fill: true,
                                onToggle: { withAnimation(OPMotion.pinnedIn) { pinnedCollapsed.toggle() } })
                        .id(pinned.id)
                        .padding(.horizontal, regular ? 32 : 16)
                        .padding(.bottom, 8)
                        .transition(.opacity.combined(with: .offset(y: 6)))
                }
                ComposerBar(model: model, focused: $composerFocused, panel: $composerPanel,
                            choosingPhotos: $choosingPhotos) { pinnedToBottom = true; sent += 1 }
            }
            .animation(OPMotion.pinnedIn, value: model.pinnedRequest?.id)
            .onChange(of: model.pinnedRequest?.id) { _, _ in pinnedCollapsed = false }
            .background(c.background)
            }
        }
        .onChange(of: composerFocused) { _, focused in if focused { collapsePinned() } }
        .onAppear {
            if panes == nil { panes = SessionPanes(sessionId: model.sessionId) { [model] in try await model.channel() } }
        }
        .onDisappear { panes?.stop() }
        .focusedSceneValue(\.sessionKeys, keys)
        .task(id: model.canSteer) {
            guard model.canSteer, !focusedOnce, HardwareKeyboard.shared.connected, model.pinnedRequest == nil else { return }
            focusedOnce = true
            composerFocused = true
        }
        .task(id: gitKey) {
            guard isConnected, let cwd = model.session?.cwd else { return }
            panes?.refreshGit(cwd: cwd)
        }
        .sheet(item: $pane) { which in
            if let panes, let session = model.session { paneSheet(which, panes: panes, session: session) }
        }
        .sheet(item: $model.commit) { commit in
            if let panes, let session = model.session {
                let cwd = commit.cwd ?? session.cwd
                CommitSheet(commit: commit, load: { await panes.commit(cwd: cwd, sha: commit.sha) },
                            fileDiff: { await panes.commitDiff(cwd: cwd, sha: commit.sha, path: $0) })
            }
        }
        .onChange(of: app.preferences.followUp, initial: true) { _, value in model.followUp = value }
        .onChange(of: app.preferences.workPhrases, initial: true) { _, value in model.workPhrases = value }
        .onChange(of: app.preferences.quiet, initial: true) { _, value in model.quiet = value }
        .onChange(of: model.session?.backgroundTasks, initial: true) { _, tasks in
            if let tasks { model.noteBackgroundTasks(tasks) }
        }
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if !regular {
                ToolbarItem(placement: .principal) { compactTitle }
                if model.session != nil {
                    ToolbarItem(placement: .topBarTrailing) { sessionMenu }
                }
            }
        }
        .toolbar(regular ? .hidden : .automatic, for: .navigationBar)
        .modifier(NamedAgentEditing(app: app, item: agent, session: model.session, trigger: $editingAgent) { navigation?.path = [] })
        .alert("Rename session", isPresented: $renaming) {
            TextField("Session name", text: $newTitle)
            Button("Cancel", role: .cancel) {}
            Button("Rename") {
                let title = newTitle.trimmingCharacters(in: .whitespacesAndNewlines)
                guard !title.isEmpty else { return }
                Task { await model.rename(title) }
            }
            .disabled(newTitle.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
        }
        .confirmationDialog("Delete this session?", isPresented: $deleting, titleVisibility: .visible) {
            Button("Delete", role: .destructive) {
                navigation?.path = []
                Task { await model.delete() }
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("Its conversation is removed from the machine for good. Files it changed stay as they are.")
        }
        .onChange(of: model.error) { _, error in
            guard let error else { return }
            app.toasts.show(OPToast(id: "session-error", kind: .error, title: error))
            UINotificationFeedbackGenerator().notificationOccurred(.error)
            model.error = nil
        }
        .onChange(of: model.pinnedRequest?.id) { _, id in
            guard id != nil, let request = model.pinnedRequest else { return }
            UIAccessibility.post(notification: .announcement, argument: "Needs you: \(request.title)")
            UINotificationFeedbackGenerator().notificationOccurred(.warning)
        }
    }

    private var requestLookup: String {
        [model.linkedRequestId ?? "", String(describing: model.view.state.phase),
         String(describing: model.linkedRequestId.map { model.view.state.requestTarget($0) }),
         String(model.view.state.items.first?.ordinal ?? 0), String(model.view.state.loadingOlder),
         String(isConnected)].joined(separator: "|")
    }

    private func focusLinkedRequest() {
        if lookupRequest != model.linkedRequestId {
            lookupRequest = model.linkedRequestId
            focusedRequest = nil
            requestPages.removeAll()
        }
        guard let id = model.linkedRequestId, focusedRequest != id, model.view.state.phase == .live else { return }
        switch model.view.state.requestTarget(id) {
        case .missing where model.view.state.hasMore:
            guard isConnected, !model.view.state.loadingOlder else { return }
            if let first = model.view.state.items.first?.ordinal, requestPages.insert(first).inserted {
                Task { await model.older() }
                return
            }
            app.toasts.show(OPToast(id: "request-history", kind: .error,
                                   title: "Couldn’t load the request’s conversation. Open it again to retry."))
        case .child(let itemId):
            guard let item = model.view.state.items.first(where: { $0.id == itemId }) else { return }
            if showsPane { child = itemId; show(.agents) }
            else { requestChild = RequestAgent(item: item) }
        case .ended:
            app.toasts.show(OPToast(id: "request-ended", kind: .plain, title: "This request is no longer waiting."))
        default: break
        }
        focusedRequest = id
    }

    private struct SeenEnd: Equatable {
        var seq: Int?
        var unread: Bool
        var following: Bool
        var active: Bool
        var restoring: Bool

        init(row: ActivityRow?, following: Bool, active: Bool, restoring: Bool) {
            seq = row?.session.unreadSeq
            unread = row?.session.unreadWorker ?? false
            self.following = following
            self.active = active
            self.restoring = restoring
        }
    }

    /// Reading to the end of an unread worker session marks it read, up to the output it showed.
    private func markRead(_ seen: SeenEnd) {
        guard app.inboxOn, !keptUnread, seen.unread, seen.following, seen.active, !seen.restoring,
              let row, app.inboxAllowed(row.hostId), markingRead != seen.seq ?? 0 else { return }
        markingRead = seen.seq ?? 0
        let activity = app.activity
        Task {
            do {
                try await activity.markSession(hostId: row.hostId, sessionId: row.session.id, unread: false, upToSeq: row.session.unreadSeq)
            } catch {
                if markingRead == seen.seq ?? 0 { markingRead = nil }
            }
        }
    }

    private func startRename() {
        newTitle = model.session?.displayTitle ?? ""
        renaming = true
    }

    private func toggleArchive() {
        if model.session?.archivedAt != nil {
            Task { await model.archive(false) }
        } else {
            UINotificationFeedbackGenerator().notificationOccurred(.success)
            navigation?.path = []
            Task { await model.archive(true) }
        }
    }

    // MARK: Keys

    private var subagentsOrTasks: Bool { !work.isEmpty }

    private var keys: SessionKeys? {
        guard let session = model.session, let open = navigation?.openSession,
              open.hostId == model.hostId, open.sessionId == model.sessionId else { return nil }
        let presenting = renaming || deleting || pane != nil || model.commit != nil || showsAgents || composerPanel || choosingPhotos
        if presenting { return nil }
        let model = model, app = app, quiet = quiet
        let ready = session.preparation == nil
        var keys = SessionKeys(archived: session.archivedAt != nil, quiet: quiet)
        if model.canInterrupt { keys.stop = { Task { await model.interrupt() } } }
        if ready {
            keys.scrollToTop = { pinnedToBottom = false; toTop += 1 }
            keys.jumpToLatest = { pinnedToBottom = true; toLatest += 1 }
            if model.canSteer { keys.focusComposer = { composerFocused = true } }
            if model.canAttach { keys.attachImage = { choosingPhotos = true } }
            if model.canSteer { keys.settings = { composerPanel = true } }
            if showsPane {
                keys.agents = { show(.agents) }
            } else if subagentsOrTasks {
                keys.agents = { showsAgents = true }
            }
        }
        if canManage {
            keys.rename = { startRename() }
            keys.archive = { toggleArchive() }
            keys.delete = { deleting = true }
        }
        keys.foldSteps = { Task { try? await app.preferences.save(["quiet": .bool(!quiet)]) } }
        keys.details = { present(.details) }
        if panes?.git?.isRepo == true { keys.changes = { present(.changes) } }
        if isConnected { keys.files = { present(.files) } }
        if showsPane {
            keys.inspector = { paneOpen.toggle() }
            keys.inspectorOpen = paneOpen
        }
        return keys
    }

    // MARK: Panes

    private var showsPane: Bool { regular && model.session != nil && SidePaneSize.fits(row: rowWidth) }

    private var paneTabs: [SideTab] {
        var tabs: [SideTab] = [.details]
        if panes?.git?.isRepo == true { tabs.append(.changes) }
        if isConnected { tabs.append(.files) }
        tabs += [.agents, .jobs]
        if canTerminal { tabs.append(.terminal) }
        return tabs
    }

    private var shownTab: SideTab { paneTabs.contains(paneTab) ? paneTab : .details }

    private var paneBadges: [SideTab: Int] {
        let work = work
        return [.changes: panes?.git?.files.count ?? 0, .agents: work.working > 0 ? work.working : work.totalAgents,
                .jobs: work.tasks.count]
    }

    private func show(_ tab: SideTab) {
        paneTab = tab
        paneOpen = true
    }

    private func present(_ tab: SideTab) {
        if showsPane { return show(tab) }
        switch tab {
        case .details: pane = .details
        case .changes: pane = .changes
        case .files: pane = .files
        case .agents, .jobs:
            agentsTab = tab
            showsAgents = true
        case .terminal:
            guard let session = model.session else { return }
            if shell == nil { shell = newShell(session) }
            showsTerminal = true
        }
    }

    private func sidePane(panes: SessionPanes, session: Session) -> some View {
        let shell = shell
        return SidePane(tabs: paneTabs, badges: paneBadges, tab: shownTab, open: $paneOpen, width: $paneWidth, row: rowWidth,
                 barHeight: max(OPSize.hitTarget, headerHeight), select: show, shown: { tab in
                     switch tab {
                     case .changes: panes.refreshGit(cwd: session.cwd, after: .zero)
                     case .files: filesStamp += 1
                     case .terminal: if self.shell == nil { self.shell = newShell(session) }
                     case .details, .agents, .jobs: break
                     }
                 }) { tab in
            switch tab {
            case .details:
                DetailsSheet(panes: panes, model: model, workspace: workspace(session), inline: true)
                    .id(session.reloadedAt)
            case .changes:
                ChangesSheet(panes: panes, cwd: session.cwd, inline: true)
            case .files:
                FilesSheet(start: session.cwd, home: model.home, list: { try await panes.list($0) }, read: { await panes.read($0) },
                           inline: true, stamp: filesStamp, ops: fileOps(panes, cwd: session.cwd))
            case .agents:
                agentsPane(session)
            case .jobs:
                AgentsSheet(work: work, childrenOf: children(of:), model: model, panel: .jobs)
            case .terminal:
                if let shell {
                    TerminalPane(session: shell, focused: false) { self.shell = newShell(session) }
                        .id(shell.id)
                }
            }
        }
    }

    /// Leaving the session ends its shell, as on the web; another tab or a hidden pane keeps it.
    private var onScreen: Bool {
        guard let open = navigation?.openSession else { return false }
        return open.hostId == model.hostId && open.sessionId == model.sessionId
    }

    /// Latched once seen, so a dropped connection doesn't take the tab and its shell away.
    private var terminalScope: Bool {
        if case .ready(let scopes) = model.connection { return scopes.contains("terminal") }
        return false
    }

    private func newShell(_ session: Session) -> TerminalSession {
        app.terminals.detached(hostId: model.hostId, cwd: session.cwd)
    }

    private func agentsPane(_ session: Session) -> some View {
        let work = work
        let opened = child.flatMap { id in model.view.state.items.first { $0.id == id && $0.type == "subagent" } ?? work.agent(id) }
        return ZStack {
            AgentsSheet(work: work, childrenOf: children(of:), model: model, panel: .agents)
                .opacity(opened == nil ? 1 : 0)
                .disabled(opened != nil)
            if let opened {
                ChildCanvas(item: opened, children: children(of: opened), task: work.task(for: opened), model: model,
                            focusRequest: model.linkedRequestId) { child = nil; model.linkedRequestId = nil }
                    .id(opened.id)
            }
        }
    }

    private var gitKey: String {
        [model.session?.cwd ?? "", model.session?.updatedAt ?? "", String(model.view.state.items.count), String(isConnected)]
            .joined(separator: "|")
    }

    private func workspace(_ session: Session) -> [(String, String)] {
        let branch = session.git?.branch ?? panes?.git?.branch
        let repo = session.git?.repo
        return [("Machine", app.machineName(model.hostId, hostname: model.hostname)), ("Path", session.cwd), ("Branch", branch),
                ("Repository", repo == session.cwd || !(session.repositories ?? []).isEmpty ? nil : repo)]
            .compactMap { label, value in value.flatMap { $0.isEmpty ? nil : (label, $0) } }
    }

    @ViewBuilder private func paneSheet(_ which: SessionPanes.Pane, panes: SessionPanes, session: Session) -> some View {
        switch which {
        case .details:
            DetailsSheet(panes: panes, model: model, workspace: workspace(session))
                .id(session.reloadedAt)
                .presentationDetents([.medium, .large])
        case .changes:
            ChangesSheet(panes: panes, cwd: session.cwd)
        case .files:
            FilesSheet(start: session.cwd, home: model.home, list: { try await panes.list($0) }, read: { await panes.read($0) },
                       ops: fileOps(panes, cwd: session.cwd))
        }
    }

    /// File actions available to this device on the session's machine.
    private func fileOps(_ panes: SessionPanes, cwd: String) -> FileOps {
        guard case .ready(let scopes) = model.connection else { return FileOps() }
        let allowed = FileActionsAllowed(scopes: scopes, capabilities: model.capabilities)
        return FileOps(createFolder: allowed.mkdir ? { try await panes.createFolder($0) } : nil,
                       rename: allowed.rename ? { try await panes.rename($0, to: $1) } : nil,
                       remove: allowed.remove ? { try await panes.remove($0, recursive: $1) } : nil,
                       sessionFolders: [cwd])
    }

    // MARK: Header

    private var header: some View {
        HStack(spacing: 8) {
            if regular {
                Button { navigation?.back() } label: { OPIcon.chevronLeft.view(size: 14) }
                    .opStyle(.ghost, size: .iconSmall)
                    .foregroundStyle(c.mutedForeground)
                    .accessibilityLabel("Back")
                    .help("Back")
            }
            headerText
            if regular, model.session != nil { sessionMenu }
        }
        .padding(.leading, regular ? 12 : 16)
        .padding(.trailing, regular ? 12 : 16)
        .padding(.vertical, 8)
        .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { headerHeight = $0 }
    }

    private var headerText: some View {
        VStack(alignment: .leading, spacing: 2) {
            if regular, agent == nil {
                Text(title).opFont(.bodyStrong).foregroundStyle(c.foreground).lineLimit(1)
            }
            HStack(spacing: 6) {
                if let agent {
                    NamedAgentTitle(name: title, job: agent.job, machine: agent.machine, iconUrl: agent.iconUrl, iconColor: agent.iconColor,
                                    harness: agent.harness, working: agent.live)
                } else {
                    Text([row?.machine, row?.folder].compactMap { $0 }.joined(separator: " · "))
                        .opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1).truncationMode(.middle)
                }
                if let branch = model.session?.git?.branch {
                    HStack(spacing: 4) {
                        OPIcon.gitBranch.view(size: 12)
                        Text(branch).opFont(.monoSmall).lineLimit(1)
                    }
                    .foregroundStyle(c.mutedForeground)
                    .padding(.horizontal, 4).frame(height: 18)
                    .opBorder(c.border, radius: 4)
                    .accessibilityLabel("Branch \(branch)")
                }
                changesChip
                Spacer(minLength: 0)
                connectionPill
            }
        }
    }

    private var place: String {
        [row?.machine, row?.folder, model.session?.git?.branch].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// Phone: the machine, folder and branch ride under the title instead of taking a row of their own.
    @ViewBuilder private var compactTitle: some View {
        if let agent {
            HStack(spacing: 6) {
                if case .ready = model.connection {} else { connectionDot }
                NamedAgentTitle(name: title, job: agent.job, machine: agent.machine, iconUrl: agent.iconUrl, iconColor: agent.iconColor,
                                harness: agent.harness, working: agent.live)
            }
            .frame(maxWidth: 260)
        } else {
            placeTitle
        }
    }

    private var placeTitle: some View {
        VStack(spacing: 0) {
            Text(title).opFont(.bodyStrong).foregroundStyle(c.foreground).lineLimit(1)
            HStack(spacing: 6) {
                if case .ready = model.connection {} else { connectionDot }
                Text(place).opFont(.caption).foregroundStyle(c.mutedForeground).lineLimit(1).truncationMode(.middle)
                changesChip
            }
        }
        .frame(maxWidth: 260)
    }

    /// Uncommitted changes in the session's folder; opens Changes.
    @ViewBuilder private var changesChip: some View {
        if let git = panes?.git, git.isRepo, !git.files.isEmpty {
            let count = git.files.count
            Button { present(.changes) } label: {
                HStack(spacing: 4) {
                    OPIcon.filePen.view(size: 10).foregroundStyle(c.mutedForeground)
                    Text("\(count)").foregroundStyle(c.mutedForeground)
                    if git.additions > 0 || git.deletions > 0 {
                        Text("+\(git.additions)").foregroundStyle(c.success)
                        Text("\u{2212}\(git.deletions)").foregroundStyle(c.danger)
                    }
                }
                .opFont(.monoSmall)
                .lineLimit(1)
                .padding(.horizontal, 4).frame(height: 18)
                .opBorder(c.border, radius: 4)
                .contentShape(Rectangle().inset(by: -12))
            }
            .buttonStyle(.plain)
            .fixedSize()
            .hoverEffect(.highlight)
            .accessibilityLabel("\(count) changed \(count == 1 ? "file" : "files"), \(git.additions) additions, \(git.deletions) deletions")
            .accessibilityHint("Shows changes")
        }
    }

    @ViewBuilder private var connectionDot: some View {
        switch model.connection {
        case .connecting: Circle().fill(c.info).frame(width: 6, height: 6).pulsing(true).accessibilityLabel("Connecting")
        case .ready: EmptyView()
        case .failed(let reason): Circle().fill(reason.isFinal ? c.danger : c.faintForeground).frame(width: 6, height: 6)
            .accessibilityLabel(reason.isFinal ? "Refused" : "Offline")
        }
    }

    @ViewBuilder private var refusal: some View {
        if case .failed(let reason) = model.connection, reason.isFinal {
            OPCallout(tone: .danger) {
                HStack(alignment: .firstTextBaseline) {
                    Text(reason.message)
                    Spacer(minLength: 8)
                    if reason == .known(.signedOut), let auth {
                        Button("Sign in again") { Task { await auth.signOut() } }.opStyle(.outline, size: .small)
                    }
                }
            }
            .padding(.horizontal, regular ? 32 : 16)
            .padding(.top, 8)
        }
    }

    @ViewBuilder private var connectionPill: some View {
        switch model.connection {
        case .connecting: OPStatusPill(tone: .info, label: "Connecting", live: true)
        case .ready: EmptyView()
        case .failed(let reason): OPStatusPill(tone: reason.isFinal ? .danger : .muted, label: reason.isFinal ? "Refused" : "Offline", medium: true)
        }
    }

    // MARK: Conversation

    /// A lazy stack guesses the height of rows it hasn't drawn, so an animated jump can land past the content and
    /// leave the screen blank; jump without animation, then again once the drawn rows have their real heights.
    @MainActor static func toEnd(_ proxy: ScrollViewProxy) {
        proxy.scrollTo("end", anchor: .bottom)
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(60))
            proxy.scrollTo("end", anchor: .bottom)
        }
    }

    private func restoreReading(_ proxy: ScrollViewProxy) {
        let state = model.view.state
        guard state.phase == .live, let reading else { return }
        let blocks = Conversation(items: state.items, requests: state.requests).blocks
        switch reading.restore(items: state.items, blocks: blocks, hasMore: state.hasMore, loadingOlder: state.loadingOlder) {
        case .wait: reading.update(blocks)
        case .older: Task { await model.older() }
        case .end:
            pinnedToBottom = true
            Self.toEnd(proxy)
        case .block(let id):
            pinnedToBottom = false
            restoredAt = .now
            proxy.scrollTo(id, anchor: .top)
            Task { @MainActor in
                for wait in [60, 150, 300, 600] {
                    try? await Task.sleep(for: .milliseconds(wait))
                    proxy.scrollTo(id, anchor: .top)
                }
            }
        }
    }

    /// While a reopened conversation finds its place, landing near the end doesn't count as returning to it.
    private var restoringScroll: Bool {
        (reading?.restoring ?? false) || restoredAt.map { Date.now.timeIntervalSince($0) < 1.5 } ?? false
    }

    private func collapsePinned() {
        guard model.pinnedRequest != nil, !pinnedCollapsed else { return }
        withAnimation(OPMotion.pinnedIn) { pinnedCollapsed = true }
    }

    private var conversation: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 12) {
                    Color.clear.frame(height: 0).id("top")
                    if model.view.state.hasMore {
                        Button(model.view.state.loadingOlder ? "Loading…" : "Load older") { Task { await model.older() } }
                            .opStyle(.ghost, size: .small)
                            .frame(maxWidth: .infinity)
                            .onAppear { Task { await model.older() } }
                    }
                    switch model.view.state.phase {
                    case .loading:
                        ProgressView().frame(maxWidth: .infinity).padding(.vertical, OPSpace.block)
                    case .missing:
                        OPListEmpty(icon: .messageSquare, title: "This session is not on this machine any more.") { EmptyView() }
                    case .error:
                        OPCallout(tone: .danger) { Text(model.view.state.error ?? CloseReason.other("").message) }
                    case .live:
                        if model.view.state.items.isEmpty {
                            Text("Nothing here yet.").opFont(.footnote).foregroundStyle(c.faintForeground)
                                .frame(maxWidth: .infinity).padding(.vertical, OPSpace.block)
                        }
                    }
                    if model.view.state.phase == .live, !model.view.state.hasMore, let source = model.session?.forkedFrom {
                        let origin = HStack(spacing: 6) {
                            OPIcon.gitFork.view(size: 11).foregroundStyle(c.faintForeground)
                            Text("Forked from").opFont(.caption).foregroundStyle(c.faintForeground)
                            Text(source.title).opFont(.caption).foregroundStyle(c.mutedForeground).lineLimit(1)
                        }
                        if source.sessionId.isEmpty {
                            // Imported with Fork: the original is a conversation outside Outpost.
                            origin.accessibilityElement(children: .combine)
                        } else {
                            Button {
                                navigation?.path.append(.session(hostId: model.hostId, sessionId: source.sessionId))
                            } label: {
                                origin.contentShape(Rectangle().inset(by: -8))
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel("Forked from \(source.title)")
                        }
                    }
                    let conversation = Conversation(items: model.view.state.items, requests: model.view.state.requests)
                    ForEach(Array(conversation.blocks.enumerated()), id: \.element.id) { index, block in
                        VStack(alignment: .leading, spacing: 12) {
                            if reading?.lastSeenBefore == block.id { LastSeenLine() }
                            switch block {
                            case .item(let item):
                                CanvasItemView(item: item, model: model, open: $open)
                            case .work(let items):
                                let turn = model.view.state.turns[block.turnId]
                                let working = ["running", "starting"].contains(turn?.status ?? "") && conversation.closesTurn(at: index)
                                if quiet {
                                    RunLine(items: items, working: working,
                                            turnRunning: ["running", "starting"].contains(turn?.status ?? ""), model: model, open: $open)
                                } else {
                                    VStack(alignment: .leading, spacing: 1) {
                                        ForEach(items, id: \.id) { CanvasItemView(item: $0, model: model, open: $open) }
                                    }
                                    .padding(.leading, 12)
                                    .overlay(alignment: .leading) { Rectangle().fill(c.border).frame(width: 1) }
                                    .padding(.leading, 5)
                                }
                            }
                            if conversation.closesTurn(at: index), let turn = model.view.state.turns[block.turnId] {
                                TurnNote(turn: turn)
                            }
                        }
                        .id(block.id)
                        .onScrollVisibilityChange(threshold: 0.01) { reading?.visible(block.id, $0) }
                        .onScrollVisibilityChange(threshold: 0.99) { reading?.whole(block.id, $0) }
                    }
                    if model.working, model.view.state.items.last?.type == "user_message" {
                        HStack(spacing: 8) {
                            ProgressView().controlSize(.mini)
                            Text(model.session?.status == "starting" ? "Starting…" : "Working…")
                                .opFont(.footnote).foregroundStyle(c.mutedForeground)
                        }
                        .padding(.vertical, 4)
                        .transition(.opacity)
                    }
                    if model.session?.status == "failed", let error = model.session?.lastError,
                       model.view.state.turns[model.view.state.items.last?.turnId ?? ""]?.status != "failed" {
                        FailureNote(failure: error)
                    }
                    Color.clear.frame(height: 1).id("end")
                }
                .padding(.horizontal, regular ? 32 : 16)
                .padding(.top, 16)
                .padding(.bottom, model.pinnedRequest == nil ? 24 : 8)
            }
            .defaultScrollAnchor(.bottom, for: .initialOffset)
            // While pinned, size changes (new items, the pinned card coming or going) keep the end in view;
            // while scrolled up, nothing moves under the reader.
            .defaultScrollAnchor(pinnedToBottom ? .bottom : .top, for: .sizeChanges)
            .scrollDismissesKeyboard(.interactively)
            .onAppear {
                if reading == nil { reading = ConversationReading(account: app.account() ?? "", hostId: model.hostId, sessionId: model.sessionId) }
            }
            .onChange(of: ReadingMoment(state: model.view.state), initial: true) { _, _ in restoreReading(proxy) }
            .onChange(of: pinnedToBottom, initial: true) { _, on in reading?.following = on }
            .onChange(of: scenePhase, initial: true) { _, phase in
                reading?.active = phase == .active
                if phase != .active { reading?.stop() } else { reading?.schedule() }
            }
            .onDisappear { reading?.stop() }
            .onChange(of: SeenEnd(row: row, following: pinnedToBottom, active: scenePhase == .active,
                                  restoring: reading?.restoring ?? true), initial: true) { _, seen in markRead(seen) }
            .onChange(of: sent) { _, _ in Self.toEnd(proxy) }
            .onChange(of: toLatest) { _, _ in Self.toEnd(proxy) }
            .onChange(of: toTop) { _, _ in withAnimation { proxy.scrollTo("top", anchor: .top) } }
            // Simultaneous, or this tap takes links in the text away from them.
            .simultaneousGesture(TapGesture().onEnded { composerFocused = false; collapsePinned() })
            .onChange(of: model.view.state.items.count) { _, _ in if pinnedToBottom { Self.toEnd(proxy) } }
            .onScrollPhaseChange { _, phase in
                userScrolling = phase.isScrolling
                if phase == .interacting { collapsePinned() }
            }
            // The bottom anchor can leave a conversation that fits off its top, floating mid-screen.
            .onScrollGeometryChange(for: Bool.self) { g in
                g.contentSize.height <= g.containerSize.height
                    && abs(g.contentOffset.y + g.contentInsets.top) > 0.5
            } action: { _, adrift in
                if adrift { proxy.scrollTo("top", anchor: .top) }
            }
            // Content can grow under the reader (a diagram drawing, an image loading), and the keyboard or an inset
            // can shift the offset: only the reader's own upward scroll unpins.
            .onScrollGeometryChange(for: ScrollSpot.self) { g in
                ScrollSpot(offset: g.contentOffset.y, distance: g.contentSize.height + g.contentInsets.bottom - g.visibleRect.maxY)
            } action: { old, new in
                if new.distance < 80 { if !restoringScroll { pinnedToBottom = true } } else if userScrolling, new.offset < old.offset - 0.5 { pinnedToBottom = false }
                showsJump = new.distance > 240
            }

            .overlay(alignment: .bottom) {
                let work = work
                if !showsPane, !work.isEmpty {
                    AgentsPill(work: work) { tab in
                        agentsTab = tab
                        showsAgents = true
                    }
                    .padding(.bottom, 8)
                    .sheet(isPresented: $showsAgents) {
                        AgentsSheet(work: self.work, childrenOf: children(of:), model: model, tab: agentsTab)
                    }
                }
            }
            .overlay(alignment: .bottomTrailing) {
                if showsJump {
                    Button { Self.toEnd(proxy) } label: {
                        OPIcon.symbol("arrow.down").view(size: 14)
                    }
                    .opStyle(.secondary, size: .icon)
                    .clipShape(Circle())
                    .opShadow(.lg)
                    .accessibilityLabel("Jump to latest")
                    .padding(16)
                }
            }
        }
    }
}

/// What can move a reopened conversation to where it was read to.
private struct ReadingMoment: Equatable {
    var phase: String
    var count: Int
    var first: String?
    var loadingOlder: Bool

    init(state: SessionState) {
        phase = "\(state.phase)"
        count = state.items.count
        first = state.items.first?.id
        loadingOlder = state.loadingOlder
    }
}

private struct ScrollSpot: Equatable {
    var offset: CGFloat
    var distance: CGFloat
}
