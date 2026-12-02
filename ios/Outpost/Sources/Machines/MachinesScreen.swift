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
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.op) private var c

    var body: some View {
        PageScroll {
            if regular {
                OPPageHeader(title: "Machines") {
                    Button("Add a machine") { adding = true }.opStyle(.accentOutline, size: .small)
                        .keyboardShortcut("n", modifiers: [.command, .shift])
                }
            }
            MachineList(app: app, hosts: model.hosts, failed: model.failed, regular: regular,
                        open: { navigation.path.append(.machine(hostId: $0.hostId)) },
                        add: { adding = true }, rename: { renaming = $0 }, remove: { removing = $0 })
        }
        .refreshable { await model.load(app.transport.manager) }
        .onChange(of: navigation.refreshes) {
            if navigation.selection == .machines, navigation.path.isEmpty { Task { await model.load(app.transport.manager) } }
        }
        .toolbar {
            if !regular {
                ToolbarItem(placement: .primaryAction) {
                    Button { adding = true } label: { OPIcon.plus.view(size: 14) }
                        .accessibilityLabel("Add a machine")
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
                                   added: regular ? RelativeTime.long(host.enrolledAt) : nil) { open(host) }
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
        .accessibilityLabel("\(name), \(online ? "Online" : "Offline"), \(subtitle)")
    }
}
