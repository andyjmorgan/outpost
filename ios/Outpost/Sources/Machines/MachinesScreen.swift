import OutpostModel
import OutpostTransport
import SwiftUI

struct MachinesScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @State private var model = MachinesListModel()
    @State private var adding = false
    @State private var renaming: RelayHost?
    @State private var removing: RelayHost?
    @SceneStorage("machines.selected") private var selectedHost = ""
    @State private var highlighted: String?
    @State private var autoSelected = false
    @State private var width: CGFloat = 0
    @FocusState private var listFocused: Bool
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.op) private var c

    private var docked: Bool { regular && width >= 880 && model.hosts?.isEmpty != true }

    private var current: String? {
        let id = docked ? selectedHost : highlighted
        return id?.isEmpty == false ? id : nil
    }

    private var sorted: [RelayHost] {
        MachineText.sorted(model.hosts ?? [], online: \.online) { app.machineName($0.hostId, relay: $0) }
    }

    var body: some View {
        Group {
            if docked {
                HStack(spacing: 0) {
                    list.frame(width: 340)
                    Rectangle().fill(c.border).frame(width: 1).ignoresSafeArea(edges: .bottom)
                    detail.frame(maxWidth: .infinity)
                }
            } else {
                list
            }
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
        .onChange(of: model.hosts) { _, hosts in
            guard let hosts else { return }
            if !selectedHost.isEmpty, !hosts.contains(where: { $0.hostId == selectedHost }) { selectedHost = "" }
            if !autoSelected, docked, selectedHost.isEmpty, let first = sorted.first {
                selectedHost = first.hostId
            }
            autoSelected = true
        }
        .onAppear { if HardwareKeyboard.shared.connected { listFocused = true } }
        .modifier(MachinesLifecycle(app: app, navigation: navigation, model: model, adding: $adding,
                                    renaming: $renaming, removing: $removing))
    }

    @ViewBuilder private var detail: some View {
        if let host = current {
            MachineScreen(app: app, navigation: navigation, hostId: host, docked: true).id(host)
        } else {
            VStack(spacing: 8) {
                OPIcon.server.view(size: OPSize.iconLarge).foregroundStyle(c.faintForeground)
                Text("Select a machine").opFont(.footnote).foregroundStyle(c.mutedForeground)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private var list: some View {
        ScrollViewReader { proxy in
            PageScroll {
                if regular {
                    OPPageHeader(title: "Machines") {
                        Button("Add") { adding = true }.opStyle(.accentOutline, size: .small)
                            .accessibilityLabel("Add a machine")
                            .keyboardShortcut("n", modifiers: [.command, .shift])
                    }
                }
                MachineList(app: app, hosts: model.hosts, failed: model.failed, regular: regular && !docked,
                            selected: docked || listFocused ? current : nil,
                            open: { open($0.hostId) },
                            add: { adding = true }, rename: { renaming = $0 }, remove: { removing = $0 })
                    .focusable()
                    .focused($listFocused)
                    .focusEffectDisabled()
                    .onKeyPress(.upArrow) { move(-1) }
                    .onKeyPress(.downArrow) { move(1) }
                    .onKeyPress(keys: [.return, .rightArrow, .space]) { _ in
                        guard !docked, let host = current else { return .ignored }
                        open(host)
                        return .handled
                    }
            }
            .refreshable { await model.load(app.transport.manager) }
            .onChange(of: current) { _, id in
                if listFocused, let id { withAnimation(.snappy(duration: 0.2)) { proxy.scrollTo(id) } }
            }
        }
    }

    private func open(_ hostId: String) {
        if docked {
            selectedHost = hostId
        } else {
            highlighted = hostId
            navigation.path.append(.machine(hostId: hostId))
        }
    }

    private func move(_ step: Int) -> KeyPress.Result {
        let ids = sorted.map(\.hostId)
        guard !ids.isEmpty else { return .ignored }
        let index = ids.firstIndex { $0 == current }.map { $0 + step } ?? (step > 0 ? 0 : ids.count - 1)
        let id = ids[min(max(index, 0), ids.count - 1)]
        if docked { selectedHost = id } else { highlighted = id }
        return .handled
    }
}

private struct MachinesLifecycle: ViewModifier {
    let app: AppModel
    let navigation: AppNavigation
    let model: MachinesListModel
    @Binding var adding: Bool
    @Binding var renaming: RelayHost?
    @Binding var removing: RelayHost?
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.scenePhase) private var scenePhase

    func body(content: Content) -> some View {
        content
            .onChange(of: navigation.refreshes) {
                if navigation.selection == .machines, navigation.path.isEmpty { Task { await model.load(app.transport.manager) } }
            }
            .toolbar {
                if !regular {
                    ToolbarItem(placement: .primaryAction) {
                        Button { adding = true } label: { OPIcon.plus.view(size: 14) }
                            .accessibilityLabel("Add a machine")
                            .help("Add a machine")
                            .keyboardShortcut("n", modifiers: [.command, .shift])
                    }
                }
            }
            .task(id: scenePhase == .active) {
                guard scenePhase == .active else { return }
                model.onAdded = { host in
                    adding = false
                    app.toasts.show(OPToast(id: "added-\(host.hostId)", kind: .success,
                                            title: "\(app.machineName(host.hostId, relay: host)) was added"))
                    UINotificationFeedbackGenerator().notificationOccurred(.success)
                }
                await model.poll(app.transport.manager)
            }
            .sheet(isPresented: $adding) {
                AddMachineSheet(command: MachineText.installCommand(server: app.transport.server))
            }
            .sheet(item: $renaming) { host in
                RenameMachineSheet(current: app.machineName(host.hostId, relay: host),
                                   hostname: hostname(host)) {
                    let name = $0
                    Task { await app.rename(host.hostId, to: name) }
                }
            }
            .sheet(item: $removing) { host in
                let name = app.machineName(host.hostId, relay: host)
                ConfirmSheet(title: "Remove \(name)?", message: "It needs the install command to come back.", action: "Remove") {
                    Task {
                        if await app.removeMachine(host.hostId, name: name) { await model.load(app.transport.manager) }
                    }
                }
            }
    }

    private func hostname(_ host: RelayHost) -> String {
        app.activity.hostnames[host.hostId] ?? host.name ?? "Unnamed machine"
    }
}

extension RelayHost: @retroactive Identifiable {
    public var id: String { hostId }
}

/// The summary line and one plain row per machine; drawn from data so the gallery can show every state.
struct MachineList: View {
    let app: AppModel?
    let hosts: [RelayHost]?
    let failed: Bool
    let regular: Bool
    var selected: String?
    var names: [String: String] = [:]
    let open: (RelayHost) -> Void
    let add: () -> Void
    var rename: (RelayHost) -> Void = { _ in }
    var remove: (RelayHost) -> Void = { _ in }
    @Environment(\.op) private var c

    private func name(_ host: RelayHost) -> String {
        app?.machineName(host.hostId, relay: host) ?? names[host.hostId] ?? host.name ?? "Unnamed machine"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if failed {
                OPCallout(tone: .danger) { Text("Machines could not be loaded. Trying again.").opFont(.footnote) }
            }
            if let hosts, hosts.isEmpty {
                empty
            } else {
                VStack(alignment: .leading, spacing: 0) {
                    Text(hosts.map { h in MachineText.summary(online: h.filter(\.online).count, total: h.count) } ?? "Loading…")
                        .opFont(.footnote).foregroundStyle(c.mutedForeground)
                        .padding(.bottom, 6)
                    let sorted = MachineText.sorted(hosts ?? [], online: \.online, name: name)
                    ForEach(Array(sorted.enumerated()), id: \.element.hostId) { index, host in
                        Rectangle().fill(c.border).frame(height: index == 0 ? 1 : 0.5).padding(.leading, index == 0 ? 0 : 28)
                        MachineRow(name: name(host), subtitle: MachineText.subtitle(host), online: host.online,
                                   added: regular ? RelativeTime.long(host.enrolledAt) : nil,
                                   selected: host.hostId == selected) { open(host) }
                            .id(host.hostId)
                            .contextMenu {
                                Button("Rename…") { rename(host) }
                                Button("Copy Name") { UIPasteboard.general.string = name(host) }
                                Button("Remove…", role: .destructive) { remove(host) }
                            }
                    }
                }
            }
        }
    }

    private var empty: some View {
        VStack(spacing: 12) {
            OPIcon.server.view(size: 20).foregroundStyle(c.mutedForeground)
            Text("No machines yet").opFont(.bodyMedium).foregroundStyle(c.foreground)
            Button("Add a machine", action: add).opStyle(.accentOutline, size: .small)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 56)
    }
}

struct MachineRow: View {
    let name: String
    let subtitle: String
    let online: Bool
    var added: String?
    var selected = false
    let open: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        Button(action: open) {
            HStack(spacing: 12) {
                OPIcon.server.view(size: 14).foregroundStyle(online ? c.accent : c.faintForeground)
                VStack(alignment: .leading, spacing: 0) {
                    Text(name).opFont(.bodyStrong).foregroundStyle(c.foreground).lineLimit(1)
                    Text(subtitle).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1)
                }
                Spacer(minLength: 8)
                if let added {
                    Text(added).opFont(.mono).foregroundStyle(c.faintForeground).lineLimit(1).fixedSize()
                }
                OPStatusPill(tone: online ? .success : .muted, label: online ? "Online" : "Offline", medium: !online)
            }
            .padding(.vertical, 8)
            .frame(minHeight: 52)
            .contentShape(Rectangle())
        }
        .buttonStyle(OPRowButtonStyle())
        .background(selected ? c.elevated : .clear)
        .accessibilityLabel("\(name), \(online ? "Online" : "Offline"), \(subtitle)")
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}
