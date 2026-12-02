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
                MachineScreen(app: app, navigation: navigation, hostId: hostId)
            case .terminal:
                OPListEmpty(icon: .squareTerminal, title: "Terminals come in slice 8") { EmptyView() }
            case .canvasGallery:
                CanvasGallery(app: app)
            case .machinesGallery:
                MachinesGallery(app: app)
            }
        }
        .background(c.background)
    }
}

/// A first session row: the full Activity row comes in slice 5.
struct SessionRowView: View {
    let row: ActivityRow
    @Environment(\.op) private var c

    var body: some View {
        let state = SessionDisplayState(row.session, stale: row.stale)
        HStack(spacing: 12) {
            OPSessionIcon(harness: Harness(row.session.harness.rawValue), size: .md, dim: row.session.status == "idle",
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
