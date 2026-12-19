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
            .toolbar(regular ? .hidden : .automatic, for: .navigationBar)
            .toolbarBackground(c.background, for: .navigationBar)
    }

    @ViewBuilder private var content: some View {
        switch destination {
        case .activity: ActivityScreen(app: app, navigation: navigation)
        case .agents: AgentsScreen(app: app, navigation: navigation)
        case .triggers: TriggersScreen(app: app, navigation: navigation)
        case .machines: MachinesScreen(app: app, navigation: navigation)
        case .preferences: PreferencesScreen(app: app, navigation: navigation)
        case .inbox: InboxScreen(app: app, navigation: navigation)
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
                    .id(route)
            case .request(let hostId, let sessionId, let requestId):
                SessionScreen(app: app, hostId: hostId, sessionId: sessionId, requestId: requestId)
                    .id(route)
            case .machine(let hostId):
                MachineScreen(app: app, navigation: navigation, hostId: hostId).id(hostId)
            case .terminal(let hostId):
                MachineTerminalScreen(app: app, hostId: hostId).id(hostId)
            case .inboxNote(let hostId, let noteId):
                InboxNoteScreen(app: app, navigation: navigation, hostId: hostId, noteId: noteId)
            case .inboxQuestion(let hostId, let questionId):
                InboxQuestionScreen(app: app, navigation: navigation, hostId: hostId, questionId: questionId)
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
                ActivityLocation(row: row)
            }
            Spacer(minLength: 8)
            OPStatusPill(tone: OutpostTone(state.tone), label: state.label, live: state.live, medium: state.tone == .muted)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 12)
        .accessibilityElement(children: .combine)
    }
}
