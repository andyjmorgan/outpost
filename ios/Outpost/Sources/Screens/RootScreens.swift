import OutpostModel
import OutpostTransport
import SwiftUI

/// A destination's root screen, with the title, its primary action and the account menu.
struct RootScreen: View {
    let destination: Destination
    let app: AppModel
    let navigation: AppNavigation
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c

    var body: some View {
        content
            .background(c.background)
            .navigationTitle(destination.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                if regular { ToolbarItem(placement: .principal) { Color.clear } }
                ToolbarItem(placement: .topBarTrailing) { AccountMenu(app: app) }
            }
            .toolbarBackground(c.background, for: .navigationBar)
    }

    @ViewBuilder private var content: some View {
        switch destination {
        case .activity: ActivityScreen(app: app, navigation: navigation)
        case .agents: AgentsScreen(app: app, navigation: navigation)
        case .machines: MachinesScreen(app: app, navigation: navigation)
        case .preferences: PreferencesScreen(app: app, navigation: navigation)
        }
    }
}

/// The page frame: 16 pt margins on the phone, 24 or 32 beside the sidebar, at most 1400 wide.
struct PageScroll<Content: View>: View {
    var maxWidth: CGFloat = 1400
    @ViewBuilder var content: Content

    var body: some View {
        GeometryReader { geometry in
            let inset: CGFloat = geometry.size.width < 768 ? (geometry.size.width < 600 ? OPSpace.gutter : OPSpace.page) : OPSpace.pageWide
            ScrollView {
                VStack(alignment: .leading, spacing: geometry.size.width < 768 ? 16 : 24) { content }
                    .frame(maxWidth: maxWidth, alignment: .leading)
                    .frame(maxWidth: .infinity)
                    .padding(inset)
            }
        }
    }
}

struct RouteScreen: View {
    let route: Route
    let app: AppModel
    let navigation: AppNavigation
    @Environment(\.op) private var c

    var body: some View {
        Group {
            switch route {
            case .session(let hostId, let sessionId), .agentChat(let hostId, let sessionId):
                SessionScreen(app: app, hostId: hostId, sessionId: sessionId)
            case .machine(let hostId):
                MachineScreen(app: app, hostId: hostId)
            case .terminal:
                OPListEmpty(icon: .squareTerminal, title: "Terminals come in slice 8") { EmptyView() }
            case .transportCheck:
                TransportCheckView(transport: app.transport)
            case .designCatalog:
                DesignCatalogView()
            }
        }
        .background(c.background)
    }
}

// MARK: - Activity

struct ActivityScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c

    private var rows: [ActivityRow] { app.activity.rows.filter { $0.session.archivedAt == nil && $0.session.agent == nil } }

    var body: some View {
        PageScroll {
            if regular {
                OPPageHeader(title: "Activity") {
                    Button {} label: { Label("New session", systemImage: "plus") }
                        .opStyle(.primary).disabled((app.activity.machines?.online ?? 0) == 0)
                }
            }
            if !app.activity.loaded {
                ProgressView().frame(maxWidth: .infinity).padding(.vertical, OPSpace.block)
            } else if rows.isEmpty {
                OPListCard {
                    OPListEmpty(icon: .activity, title: "No sessions yet",
                                hint: (app.activity.machines?.online ?? 0) == 0 ? "Your machines are offline." : nil) { EmptyView() }
                }
            } else {
                OPListCard {
                    ForEach(rows) { row in
                        Button {
                            navigation.open(hostId: row.hostId, session: row.session.id, agent: false)
                        } label: { SessionRowView(row: row) }
                            .buttonStyle(OPRowButtonStyle())
                    }
                }
            }
        }
        .toolbar {
            if !regular {
                ToolbarItem(placement: .primaryAction) {
                    Button {} label: { OPIcon.plus.view(size: 14) }
                        .disabled((app.activity.machines?.online ?? 0) == 0)
                        .accessibilityLabel("New session")
                }
            }
        }
    }
}

/// A first session row: the full Activity row comes in slice 5.
struct SessionRowView: View {
    let row: ActivityRow
    @Environment(\.op) private var c

    var body: some View {
        let state = SessionDisplayState(row.session, stale: row.stale)
        HStack(spacing: 12) {
            OPSessionIcon(harness: Harness(row.session.harness), size: .md, dim: row.session.status == "idle",
                          working: state.live, count: row.session.backgroundTasks.count)
            VStack(alignment: .leading, spacing: 2) {
                Text(row.title).opFont(.bodyMedium).foregroundStyle(c.foreground).lineLimit(1)
                Text([row.stale ? "Reconnecting…" : row.machine, row.session.preparation?.branch ?? row.folder]
                    .filter { !$0.isEmpty }.joined(separator: " · "))
                    .opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1).truncationMode(.middle)
            }
            Spacer(minLength: 8)
            OPStatusPill(tone: OutpostTone(state.tone), label: state.label, live: state.live, medium: state.tone == .muted)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
        .accessibilityElement(children: .combine)
    }
}

// MARK: - Agents

struct AgentsScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @Environment(\.layoutIsRegular) private var regular

    private var rows: [ActivityRow] { app.activity.rows.filter { $0.session.archivedAt == nil && $0.session.agent != nil } }

    var body: some View {
        PageScroll {
            if regular {
                OPPageHeader(title: "Agents") {
                    Button {} label: { Label("Create agent", systemImage: "plus") }.opStyle(.primary).disabled(true)
                }
            }
            OPListCard {
                if rows.isEmpty {
                    OPListEmpty(icon: .bot, title: "No agents yet") { EmptyView() }
                } else {
                    ForEach(rows) { row in
                        Button { navigation.open(hostId: row.hostId, session: row.session.id, agent: true) } label: {
                            SessionRowView(row: row)
                        }
                        .buttonStyle(OPRowButtonStyle())
                    }
                }
            }
        }
    }
}

// MARK: - Machines

struct MachinesScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c
    @State private var hosts: [RelayHost] = []

    var body: some View {
        PageScroll {
            if regular {
                OPPageHeader(title: "Machines") {
                    Button {} label: { Label("Add a machine", systemImage: "plus") }.opStyle(.primary)
                }
            }
            OPListCard {
                if hosts.isEmpty {
                    OPListEmpty(icon: .server, title: "No machines yet") { EmptyView() }
                } else {
                    ForEach(hosts, id: \.hostId) { host in
                        Button { navigation.path.append(.machine(hostId: host.hostId)) } label: {
                            let name = app.activity.hosts.first { $0.hostId == host.hostId }?.machine ?? host.name ?? "Unnamed machine"
                            HStack(spacing: 12) {
                                OPIconTile(icon: .monitor, tone: host.online ? .success : .muted)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(name).opFont(.bodyMedium).foregroundStyle(c.foreground).lineLimit(1)
                                    Text([host.os, host.arch].compactMap { $0 }.joined(separator: " · "))
                                        .opFont(.footnote).foregroundStyle(c.mutedForeground)
                                }
                                Spacer()
                                OPStatusPill(tone: host.online ? .success : .muted, label: host.online ? "Online" : "Offline",
                                             medium: !host.online)
                            }
                            .padding(.horizontal, 16).padding(.vertical, 12)
                        }
                        .buttonStyle(OPRowButtonStyle())
                    }
                }
            }
        }
        .toolbar {
            if !regular {
                ToolbarItem(placement: .primaryAction) {
                    Button {} label: { OPIcon.plus.view(size: 14) }.accessibilityLabel("Add a machine")
                }
            }
        }
        .task {
            while !Task.isCancelled {
                if let list = try? await app.transport.manager.fetchHosts() { hosts = list }
                try? await Task.sleep(for: .seconds(4))
            }
        }
    }
}

struct MachineScreen: View {
    let app: AppModel
    let hostId: String

    var body: some View {
        PageScroll {
            OPPageHeader(title: app.activity.hosts.first { $0.hostId == hostId }?.machine ?? "Machine") { EmptyView() }
            OPCallout { Text("The machine page comes in slice 7.") }
        }
        .navigationTitle(app.activity.hosts.first { $0.hostId == hostId }?.machine ?? "Machine")
        .navigationBarTitleDisplayMode(.inline)
    }
}

// MARK: - Preferences

struct PreferencesScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c
    @AppStorage("outpost.palette") private var palette = OutpostPalette.outpost
    @AppStorage("outpost.appearance") private var appearance = "system"
    @State private var server = ""

    var body: some View {
        PageScroll(maxWidth: OPSize.form) {
            if regular { OPPageHeader(title: "Preferences") { EmptyView() } }
            OPFormSection(title: "Appearance") {
                OPSettingsCard {
                    OPSettingsRow(label: "Mode", hint: "Light or dark is kept on this device only.") {
                        OPPick(label: "Mode", selection: $appearance, options: [("system", "System"), ("dark", "Dark"), ("light", "Light")])
                    }
                }
                OPOptionCards(selection: $palette, options: OutpostPalette.allCases, accessibilityLabel: "Palette") { option in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(option == .outpost ? "Outpost" : "Boring").opFont(.bodyMedium).foregroundStyle(c.foreground)
                        Text(option == .outpost ? "Sage and graphite" : "Neutral greys").opFont(.footnote).foregroundStyle(c.mutedForeground)
                    }
                }
            }
            #if DEBUG
            OPFormSection(title: "Developer") {
                OPSettingsCard {
                    OPSettingsRow(label: "Server") {
                        TextField("", text: $server, prompt: Text("http://127.0.0.1:18080"))
                            .opFont(.mono).multilineTextAlignment(.trailing)
                            .autocorrectionDisabled().textInputAutocapitalization(.never).keyboardType(.URL)
                            .onSubmit { if let url = URL(string: server) { app.use(server: url) } }
                    }
                    Button { navigation.path.append(.transportCheck) } label: {
                        OPSettingsRow(label: "Transport check") { OPIcon.chevronRight.view(size: 12).foregroundStyle(c.faintForeground) }
                    }
                    .buttonStyle(OPRowButtonStyle())
                    Button { navigation.path.append(.designCatalog) } label: {
                        OPSettingsRow(label: "Design catalog") { OPIcon.chevronRight.view(size: 12).foregroundStyle(c.faintForeground) }
                    }
                    .buttonStyle(OPRowButtonStyle())
                }
            }
            #endif
        }
        .onAppear { server = app.transport.server.absoluteString }
    }
}

// MARK: - Session (slice 5)

struct SessionScreen: View {
    let app: AppModel
    let hostId: String
    let sessionId: String

    var body: some View {
        let row = app.activity.rows.first { $0.hostId == hostId && $0.session.id == sessionId }
        PageScroll {
            if let row { SessionRowView(row: row) }
            OPCallout { Text("The session screen comes in slice 5.") }
        }
        .navigationTitle(row?.title ?? "Session")
        .navigationBarTitleDisplayMode(.inline)
    }
}
