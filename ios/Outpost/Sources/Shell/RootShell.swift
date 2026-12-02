import OutpostModel
import OutpostTransport
import SwiftUI

/// Picks the layout from the window's measured width: below 768 pt the phone layout, a drawer over one stack;
/// from 768 pt a persistent sidebar beside the detail stack.
struct RootShell: View {
    let app: AppModel
    @State private var navigation = AppNavigation()
    @SceneStorage("outpost.navigation") private var savedNavigation = Data()
    @SceneStorage("outpost.sidebarVisible") private var sidebarVisible = true
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        GeometryReader { geometry in
            // The rule is the window's width; the safe area takes ~124 pt off a landscape iPhone.
            let regular = geometry.size.width + geometry.safeAreaInsets.leading + geometry.safeAreaInsets.trailing >= 768
            Group {
                if regular {
                    SplitShell(app: app, navigation: navigation, sidebarVisible: $sidebarVisible)
                } else {
                    PhoneShell(app: app, navigation: navigation)
                }
            }
            .environment(\.layoutIsRegular, regular)
            .environment(navigation)
            .overlay(alignment: .top) {
                OPToastOverlay(center: app.toasts)
                    .padding(.top, geometry.safeAreaInsets.top + OPSize.bar
                        + (app.waiting(excluding: navigation.openSession).isEmpty ? 0 : 32))
                    .ignoresSafeArea()
            }
        }
        .onAppear { if !savedNavigation.isEmpty { navigation.saved = savedNavigation } }
        .onChange(of: navigation.saved) { _, data in savedNavigation = data }
        .onChange(of: app.activity.rows) { _, _ in
            app.noticeTransitions(open: navigation.openSession, navigation: navigation)
        }
        .onChange(of: scenePhase, initial: true) { _, phase in
            if phase == .active { app.resume() } else if phase == .background { app.pause() }
        }
    }
}

// MARK: - Phone

struct PhoneShell: View {
    let app: AppModel
    @Bindable var navigation: AppNavigation
    @Environment(\.op) private var c
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        ZStack(alignment: .leading) {
            NavigationStack(path: $navigation.path) {
                RootScreen(destination: navigation.selection, app: app, navigation: navigation)
                    .needsYouStrip(app: app, navigation: navigation)
                    .toolbar {
                        ToolbarItem(placement: .topBarLeading) {
                            Button { withAnimation(drawerAnimation) { navigation.drawerOpen = true } } label: {
                                OPIcon.menu.view(size: 14)
                            }
                            .opStyle(.ghost, size: .icon)
                            .accessibilityLabel("Open navigation")
                        }
                    }
                    .navigationDestination(for: Route.self) {
                        RouteScreen(route: $0, app: app, navigation: navigation).needsYouStrip(app: app, navigation: navigation)
                    }
            }

            if navigation.drawerOpen {
                Color.black.opacity(0.60).ignoresSafeArea()
                    .onTapGesture { withAnimation(drawerAnimation) { navigation.drawerOpen = false } }
                    .accessibilityHidden(true)
                    .transition(.opacity)
                NavigationContent(app: app, navigation: navigation, inDrawer: true)
                    .frame(width: OPSize.sidebar)
                    .background(c.sidebar.ignoresSafeArea())
                    .overlay(alignment: .trailing) { Rectangle().fill(c.border).frame(width: 1).ignoresSafeArea() }
                    .transition(reduceMotion ? .opacity : .move(edge: .leading))
                    .accessibilityAddTraits(.isModal)
            }
        }
    }

    private var drawerAnimation: Animation { reduceMotion ? .linear(duration: 0.01) : OPMotion.panelIn }
}

// MARK: - Regular

/// A sidebar beside one detail stack. Not NavigationSplitView: that collapses to one column whenever the
/// size class is compact (a landscape iPhone), and the layout rule here is measured width.
struct SplitShell: View {
    let app: AppModel
    @Bindable var navigation: AppNavigation
    @Binding var sidebarVisible: Bool
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 0) {
            if sidebarVisible {
                NavigationContent(app: app, navigation: navigation, inDrawer: false)
                    .frame(width: OPSize.sidebar)
                    .background(c.sidebar.ignoresSafeArea())
                    .overlay(alignment: .trailing) { Rectangle().fill(c.border).frame(width: 1).ignoresSafeArea() }
                    .transition(.move(edge: .leading))
            }
            NavigationStack(path: $navigation.path) {
                RootScreen(destination: navigation.selection, app: app, navigation: navigation)
                    .needsYouStrip(app: app, navigation: navigation)
                    .toolbar { sidebarToggle }
                    .navigationDestination(for: Route.self) {
                        RouteScreen(route: $0, app: app, navigation: navigation)
                            .needsYouStrip(app: app, navigation: navigation)
                    }
            }
        }
    }

    private var sidebarToggle: some ToolbarContent {
        ToolbarItem(placement: .topBarLeading) {
            Button { withAnimation(OPMotion.sidebar) { sidebarVisible.toggle() } } label: {
                OPIcon.panelLeftClose.view(size: 14)
            }
            .opStyle(.ghost, size: .icon)
            .accessibilityLabel(sidebarVisible ? "Collapse navigation" : "Expand navigation")
            .keyboardShortcut("s", modifiers: [.command, .control])
        }
    }
}

// MARK: - Needs you strip

private struct NeedsYouStrip: ViewModifier {
    let app: AppModel
    let navigation: AppNavigation
    @Environment(\.op) private var c
    @Environment(\.layoutIsRegular) private var regular

    func body(content: Content) -> some View {
        content.safeAreaInset(edge: .top, spacing: 0) {
            let waiting = app.waiting(excluding: navigation.openSession)
            if let first = waiting.first {
                Button {
                    navigation.open(hostId: first.hostId, session: first.session.id, agent: first.session.agent != nil)
                } label: {
                    HStack(spacing: 8) {
                        Circle().fill(c.warning).frame(width: OPSize.dot, height: OPSize.dot).pulsing()
                        Text(first.title).fontWeight(.semibold).foregroundStyle(c.foreground).lineLimit(1)
                        Text(first.machine).foregroundStyle(c.mutedForeground).lineLimit(1).layoutPriority(-1)
                        Spacer(minLength: 4)
                        HStack(spacing: 4) {
                            if waiting.count > 1 {
                                Text("+\(waiting.count - 1)").opFont(.micro).monospacedDigit()
                                    .padding(.horizontal, 6).padding(.vertical, 1)
                                    .background(c.warning.opacity(0.15), in: Capsule())
                            }
                            Text("Needs you").fontWeight(.medium)
                            OPIcon.chevronRight.view(size: 14)
                        }
                        .foregroundStyle(c.warning)
                        .fixedSize()
                    }
                    .opFont(.footnote)
                    .padding(.horizontal, regular ? 20 : 12)
                    .frame(maxWidth: .infinity, minHeight: 32)
                    .background(c.warning.opacity(0.10))
                    .overlay(alignment: .bottom) { Rectangle().fill(c.warning.opacity(0.20)).frame(height: 1) }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(first.title), \(first.machine), needs you" + (waiting.count > 1 ? ", and \(waiting.count - 1) more" : ""))
                .transition(.opacity.combined(with: .offset(y: -4)))
            }
        }
        .animation(OPMotion.menuIn, value: app.waiting(excluding: navigation.openSession).first?.id)
    }
}

extension View {
    func needsYouStrip(app: AppModel, navigation: AppNavigation) -> some View {
        modifier(NeedsYouStrip(app: app, navigation: navigation))
    }
}

// MARK: - Account menu

struct AccountMenu: View {
    let app: AppModel
    @Environment(Auth.self) private var auth: Auth?
    @Environment(\.op) private var c
    @Environment(\.colorScheme) private var scheme
    @AppStorage("outpost.appearance") private var appearance = "system"

    var body: some View {
        Menu {
            Section {
                Button {} label: {
                    Text(app.dev ? "Local server" : auth?.name ?? "Signed in")
                    Text(app.dev ? "Development server, no sign-in" : auth?.email ?? "")
                }
                .disabled(true)
            }
            Button(scheme == .dark ? "Light mode" : "Dark mode", systemImage: scheme == .dark ? "sun.max" : "moon") {
                appearance = scheme == .dark ? "light" : "dark"
            }
            if !app.dev, let auth {
                Button("Sign out", systemImage: "rectangle.portrait.and.arrow.right", role: .destructive) {
                    app.preferences.clear()
                    Task { await auth.signOut() }
                }
            }
        } label: {
            Text(app.dev ? "LS" : Self.initials(auth?.name))
                .opFont(.overline).textCase(nil)
                .foregroundStyle(c.mutedForeground)
                .frame(width: 28, height: 28)
                .background(c.elevated, in: Circle())
                .opHitTarget()
        }
        .accessibilityLabel("Account menu")
    }

    static func initials(_ name: String?) -> String {
        let letters = (name ?? "").split(separator: " ").prefix(2).compactMap(\.first)
        return letters.isEmpty ? "U" : String(letters).uppercased()
    }
}
