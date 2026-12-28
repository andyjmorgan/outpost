import OutpostModel
import OutpostTransport
import SwiftUI

struct MachineScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    let hostId: String
    var docked = false
    @State private var model: MachineModel?
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        Group {
            if let model {
                MachineDetail(app: app, navigation: navigation, model: model, docked: docked)
            } else {
                Color.clear
            }
        }
        .onAppear {
            let m = model ?? MachineModel.shared(hostId, manager: app.transport.manager)
            m.toast = { app.toasts.show($0) }
            model = m
            m.start()
        }
        .onDisappear { model?.stop() }
        .onChange(of: scenePhase) { _, phase in
            guard let model else { return }
            if phase == .active { model.start() } else if phase == .background { model.stop() }
        }
    }
}

struct MachineDetail: View {
    let app: AppModel
    let navigation: AppNavigation?
    let model: MachineModel
    var relay: RelayHost?
    var docked = false
    @State private var renaming = false
    @State private var removing = false
    @State private var trusting = false
    @State private var browsing = false
    @State private var updatingHost = false
    @State private var importing = false
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Environment(\.op) private var c

    private var title: String {
        app.machineName(model.hostId, relay: relay, hostname: model.hostname)
    }

    private var hostname: String {
        model.hostname ?? app.activity.hostnames[model.hostId] ?? relay?.name ?? "Machine"
    }

    private var sessions: [ActivityRow] {
        app.activity.rows.filter { $0.hostId == model.hostId && $0.session.archivedAt == nil }
            .sorted { (Timestamp.parse($0.session.updatedAt) ?? .distantPast) > (Timestamp.parse($1.session.updatedAt) ?? .distantPast) }
    }

    private var reachedByActivity: Bool { app.activity.hosts.contains { $0.hostId == model.hostId } }

    var body: some View {
        PageScroll {
            if regular {
                OPPageHeader(title: title) { HStack(spacing: 4) { terminalButton; filesButton; menu } }
            }
            callouts
            PerformanceSection(status: model.metrics.status, readings: model.metrics.readings)
            sessionsSection
            if model.connected, !software.isEmpty {
                SoftwareList(items: software, busy: model.busy, canUpdate: model.canUpdate,
                             hostUpdate: model.supportsHostUpdate ? { updatingHost = true } : nil,
                             autoUpdate: app.transport.cliAutoUpdateOn && model.supportsAutoUpdate ? model.autoUpdate?.enabled : nil,
                             setAutoUpdate: { model.setAutoUpdate($0) }, update: { model.update($0) })
            }
            if let r = model.metrics.readings.last, model.connected, !(r.disks.isEmpty && r.top.isEmpty) {
                let wide = regularWidth && !dynamicTypeSize.isAccessibilitySize
                let panels = Group {
                    if !r.disks.isEmpty { StorageList(disks: r.disks) }
                    if !r.top.isEmpty { ProcessList(top: r.top, running: r.processes) }
                }
                if wide {
                    HStack(alignment: .top, spacing: 24) { panels }
                } else {
                    VStack(alignment: .leading, spacing: 16) { panels }
                }
            }
        }
        .onGeometryChange(for: Bool.self) { $0.size.width >= 760 } action: { regularWidth = $0 }
        .refreshable { await model.refresh() }
        .onChange(of: navigation?.refreshes) {
            let shown = docked ? navigation?.path.isEmpty == true : navigation?.path.last == .machine(hostId: model.hostId)
            if shown { Task { await model.refresh() } }
        }
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if !regular {
                ToolbarItem(placement: .topBarTrailing) { terminalButton }
                ToolbarItem(placement: .topBarTrailing) { filesButton }
                ToolbarItem(placement: .topBarTrailing) { menu }
            }
        }
        .onChange(of: reachedByActivity) { _, reached in if reached { model.reachedElsewhere() } }
        .sheet(isPresented: $renaming) {
            RenameMachineSheet(current: title, hostname: hostname) { name in Task { await app.rename(model.hostId, to: name) } }
        }
        .sheet(isPresented: $updatingHost) {
            ConfirmSheet(title: "Update Outpost?",
                         message: "Install the offered release and restart now. Running work is interrupted; pending approvals, plans and forms are lost.",
                         action: "Update", height: 200) { model.updateHost() }
        }
        .sheet(isPresented: $removing) {
            let name = title
            ConfirmSheet(title: "Remove \(name)?", message: "It needs the install command to come back.", action: "Remove") {
                Task {
                    guard await app.removeMachine(model.hostId, name: name) else { return }
                    if navigation?.path.last == .machine(hostId: model.hostId) { navigation?.path.removeLast() }
                }
            }
        }
        .sheet(isPresented: $importing) {
            let manager = app.transport.manager, hostId = model.hostId, prefs = app.preferences
            ImportSessionSheet(model: ImportSessionModel(machine: title, host: model.info?.host, pi: app.transport.piOn, backend: .init(
                list: { try await manager.connect(hostId).call(HostMethods.sessionsImportable, $0) },
                send: { _ = try await manager.connect(hostId).call(HostMethods.command, $0) },
                defaultMode: {
                    if !prefs.isLoaded { _ = await prefs.refresh() }
                    return prefs.defaultMode
                }))) { sessionId in
                navigation?.path.append(.session(hostId: hostId, sessionId: sessionId))
            }
        }
        .sheet(isPresented: $browsing) {
            let manager = app.transport.manager, hostId = model.hostId
            let allowed = FileActionsAllowed(scopes: model.scopes,
                                             capabilities: Set(model.info?.host?.capabilities ?? []))
            FilesSheet(start: model.home ?? "/", home: model.home,
                       list: { path in
                           try await manager.connect(hostId).call(HostMethods.filesList,
                               FilesListParams(path: path, includeDotNames: true, allowOutsideHome: true)).entries
                       },
                       read: { path in
                           do {
                               return FileText(try await manager.connect(hostId).call(HostMethods.filesRead,
                                   FilesReadParams(path: path, maxBytes: FileText.maxBytes, allowOutsideHome: true)))
                           } catch {
                               return FileText(note: SessionScreenModel.describe(error))
                           }
                       }, title: "Files on \(title)",
                       ops: FileOps(
                           createFolder: allowed.mkdir ? { try await manager.connect(hostId).createFolder($0) } : nil,
                           rename: allowed.rename ? { path, name in
                               _ = try await manager.connect(hostId).call(HostMethods.filesRename,
                                   FilesRenameParams(path: path, name: name, allowOutsideHome: true))
                           } : nil,
                           remove: allowed.remove ? { path, isDir in
                               _ = try await manager.connect(hostId).call(HostMethods.filesRemove,
                                   FilesRemoveParams(path: path, recursive: isDir, allowOutsideHome: true))
                           } : nil))
        }
        .sheet(isPresented: $trusting) {
            ConfirmSheet(title: "Connect with the new key?", message: "Only if you reinstalled the agent on this machine.",
                         action: "Connect") { Task { await model.acceptNewKey() } }
        }
    }

    @State private var regularWidth = false

    @ViewBuilder private var filesButton: some View {
        if model.connected, model.scopes.contains("terminal") {
            Button { browsing = true } label: {
                OPIcon.folderOpen.view(size: 14).foregroundStyle(c.mutedForeground)
                    .frame(width: 28, height: 28)
                    .contentShape(Rectangle().inset(by: -8))
            }
            .accessibilityLabel("Files")
            .help("Files")
        }
    }

    @ViewBuilder private var terminalButton: some View {
        if model.connected, model.scopes.contains("terminal") {
            Button {
                app.terminals.open(hostId: model.hostId, machine: title)
                navigation?.path.append(.terminal(hostId: model.hostId))
            } label: {
                OPIcon.squareTerminal.view(size: 14).foregroundStyle(c.mutedForeground)
                    .frame(width: 28, height: 28)
                    .contentShape(Rectangle().inset(by: -8))
            }
            .accessibilityLabel("Terminal")
            .help("Terminal")
        }
    }

    private var menu: some View {
        Menu {
            Button("Rename…") { renaming = true }
            Button("Copy Name") { UIPasteboard.general.string = title }
            if ImportSessionModel.offered(connected: model.connected, scopes: model.scopes,
                                          capabilities: Set(model.info?.host?.capabilities ?? [])) {
                Button("Import Session…") { importing = true }
            }
            Section {
                Button("Remove…", role: .destructive) { removing = true }
            }
        } label: {
            OPIcon.ellipsis.view(size: 14).foregroundStyle(c.mutedForeground)
                .frame(width: 28, height: 28)
                .contentShape(Rectangle().inset(by: -8))
        }
        .accessibilityLabel("Machine menu")
        .help("Machine menu")
    }

    @ViewBuilder private var callouts: some View {
        switch model.state {
        case .failed(let code, _, _) where code == CloseReason.Known.hostKeyChanged.rawValue:
            KeyChangedCallout(busy: model.accepting) { trusting = true }
        case .failed(let code, let message, _) where code == CloseReason.Known.signInToPair.rawValue:
            SignInToPairCallout(message: message) { Task { await model.attach() } }
        case .failed(let code, let message, let retrying) where !retrying:
            FinalErrorCallout(message: message, code: code)
        case .ready where !model.scopes.contains("steer"):
            OPCallout { Text("This device can only view this machine.").opFont(.footnote) }
        default:
            EmptyView()
        }
    }

    private var software: [SoftwareItem] {
        var items = softwareItems
        if app.transport.cliAutoUpdateOn, model.supportsAutoUpdate {
            for i in items.indices { items[i].failed = model.autoFailed[items[i].tool]?.target }
        }
        return items
    }

    private var softwareItems: [SoftwareItem] {
        var items: [SoftwareItem] = []
        if let v = model.version("claude") { items.append(SoftwareItem(kind: .claude, version: v, latest: model.newer["claude"])) }
        if let v = model.version("codex") { items.append(SoftwareItem(kind: .codex, version: v, latest: model.newer["codex"])) }
        if let v = model.version("antigravity") { items.append(SoftwareItem(kind: .gemini, version: v, latest: model.newer["antigravity"])) }
        if let v = model.version("grok") { items.append(SoftwareItem(kind: .grok, version: v, latest: model.newer["grok"])) }
        if app.transport.openCodeOn, let v = model.version("opencode") { items.append(SoftwareItem(kind: .opencode, version: v, latest: model.newer["opencode"])) }
        if app.transport.piOn, let v = model.version("pi") { items.append(SoftwareItem(kind: .pi, version: v, latest: model.newer["pi"])) }
        if let v = model.info?.host?.agentVersion, !v.isEmpty { items.append(SoftwareItem(kind: .agent, version: v)) }
        return items
    }

    private var sessionsNote: String {
        if app.activity.loaded, model.connected || !sessions.isEmpty { return MachineText.sessions(sessions.count) }
        if case .failed(_, _, false) = model.state { return "Not connected" }
        return "Connecting…"
    }

    private var sessionsSection: some View {
        MachineSection(title: "Sessions", note: sessionsNote) {
            if sessions.isEmpty {
                if model.connected {
                    Text("No sessions yet").opFont(.footnote).foregroundStyle(c.faintForeground).padding(.vertical, 12)
                }
            } else {
                TimelineView(.periodic(from: .now, by: 30)) { context in
                    VStack(spacing: 0) {
                        ForEach(Array(sessions.enumerated()), id: \.element.id) { index, row in
                            if index > 0 { Rectangle().fill(c.border).frame(height: 0.5).padding(.leading, 44) }
                            ActivityRowView(app: app, row: row, now: context.date) {
                                let route: Route = row.session.agent != nil
                                    ? .agentChat(hostId: row.hostId, sessionId: row.session.id)
                                    : .session(hostId: row.hostId, sessionId: row.session.id)
                                navigation?.path.append(route)
                            }
                        }
                    }
                    .padding(.horizontal, -12)
                }
            }
        }
    }
}
