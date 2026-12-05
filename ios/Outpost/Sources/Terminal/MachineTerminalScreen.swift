import OutpostModel
import SwiftUI

/// A machine's terminal: a tab per shell, and a tab per tmux session found there, attached when opened.
struct MachineTerminalScreen: View {
    let app: AppModel
    let hostId: String
    @Environment(AppNavigation.self) private var navigation: AppNavigation?
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.op) private var c

    private var store: TerminalStore { app.terminals }
    private var container: MachineTerminals? { store.container(hostId) }

    private var machine: String {
        container?.machine ?? app.activity.hosts.first { $0.hostId == hostId }?.machine ?? "Terminal"
    }

    private struct Tab: Identifiable {
        let id: String
        let title: String
        let shell: TerminalShell?
    }

    private var tabs: [Tab] {
        let sessions = store.tmux.filter { $0.hostId == hostId }.map(\.name).sorted()
        let shells = container?.shells ?? []
        let plain = shells.filter { $0.command == nil || !sessions.contains($0.title) }
            .map { Tab(id: $0.id, title: $0.title, shell: $0) }
        let tmux = sessions.map { name in
            Tab(id: "tmux-" + name, title: name, shell: shells.first { $0.command != nil && $0.title == name })
        }
        return plain + tmux
    }

    var body: some View {
        VStack(spacing: 0) {
            header
            if let container, let shell = container.shells.first(where: { $0.id == container.active }) {
                let session = store.session(shell, hostId: hostId)
                TerminalPane(session: session) { store.replace(hostId: hostId, shell: shell.id) }
                    .id(shell.id)
            } else {
                OPListEmpty(icon: .squareTerminal, title: "No shells open") {
                    Button("New shell") { newShell() }.opStyle(.outline, size: .small)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(Color(uiColor: TerminalPalette.background))
                .environment(\.op, .outpostDark)
            }
        }
        .background(Color(uiColor: TerminalPalette.background))
        .toolbar(.hidden, for: .navigationBar)
        .task(id: hostId) { await pollTmux() }
        .onChange(of: scenePhase) { _, phase in if phase == .active { store.wake() } }
    }

    private var header: some View {
        HStack(spacing: 4) {
            OPIcon.squareTerminal.view(size: 14).foregroundStyle(OutpostColors.outpostDark.accent)
            Text(machine).font(.custom("IBMPlexSans-SmBld", fixedSize: 13)).foregroundStyle(TerminalPalette.chromeText)
                .lineLimit(1)
                .padding(.trailing, 4)
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 2) {
                    ForEach(tabs) { tab in tabChip(tab) }
                    Button { newShell() } label: {
                        OPIcon.plus.view(size: 12).foregroundStyle(TerminalPalette.chromeMuted)
                            .frame(width: 24, height: 24)
                            .frame(minWidth: 32, minHeight: 36)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .hoverEffect(.highlight)
                    .accessibilityLabel("New shell")
                    .help("New shell")
                    .keyboardShortcut("t", modifiers: .command)
                }
            }
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Shells on \(machine)")
            headerButton(.minimize2, "Hide") { navigation?.back() }
            headerButton(.x, "Close the terminal") {
                store.closeAll(hostId: hostId)
                navigation?.back()
            }
        }
        .padding(.leading, 10)
        .padding(.trailing, 4)
        .frame(height: 36)
        .background(TerminalPalette.chrome)
        .overlay(alignment: .bottom) { Rectangle().fill(TerminalPalette.hairline).frame(height: 1) }
    }

    private func tabChip(_ tab: Tab) -> some View {
        let selected = tab.shell != nil && tab.shell?.id == container?.active
        return HStack(spacing: 0) {
            Button {
                if let shell = tab.shell {
                    store.activate(hostId: hostId, shell: shell.id)
                } else {
                    store.openTmux(hostId: hostId, machine: machine, name: tab.title)
                }
            } label: {
                Text(tab.title).font(.custom("IBMPlexMono", fixedSize: 12))
                    .foregroundStyle(selected ? TerminalPalette.chromeText : TerminalPalette.chromeMuted)
                    .lineLimit(1)
                    .padding(.horizontal, 8)
                    .frame(minHeight: 36)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityAddTraits(selected ? .isSelected : [])
            if let shell = tab.shell {
                Button { store.close(hostId: hostId, shell: shell.id) } label: {
                    OPIcon.x.view(size: 9).foregroundStyle(TerminalPalette.chromeMuted)
                        .frame(width: 16, height: 16)
                        .frame(minWidth: 20, minHeight: 36)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Close \(tab.title)")
            }
        }
        .padding(.trailing, tab.shell == nil ? 0 : 2)
        .background(selected ? TerminalPalette.chip : .clear, in: RoundedRectangle(cornerRadius: 4))
        .frame(height: 26)
        .hoverEffect(.highlight)
    }

    private func headerButton(_ icon: OPIcon, _ label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            icon.view(size: 13).foregroundStyle(TerminalPalette.chromeMuted)
                .frame(width: 28, height: 28)
                .frame(minWidth: 36, minHeight: 36)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .accessibilityLabel(label)
        .help(label)
    }

    private func newShell() {
        store.open(hostId: hostId, machine: machine)
    }

    private func pollTmux() async {
        while !Task.isCancelled {
            if scenePhase == .active {
                await store.loadTmux(hosts: app.activity.hosts.filter { $0.hostId == hostId })
            }
            try? await Task.sleep(for: .seconds(10))
        }
    }
}
