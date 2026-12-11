import OutpostModel
import OutpostTransport
import SwiftUI

/// Picks the layout from the window's measured width: below 768 pt the phone layout, a drawer over one stack;
/// from 768 pt a persistent sidebar beside the detail stack.
struct RootShell: View {
    let app: AppModel
    @State private var navigation = AppNavigation()
    @SceneStorage("outpost.navigation") private var savedNavigation = Data()
    // Scene storage outlives sign-out, so a screen saved by another account isn't restored.
    @SceneStorage("outpost.navigation.account") private var savedNavigationAccount = ""
    @State private var restoredNavigation = false
    @SceneStorage("outpost.sidebarVisible") private var sidebarVisible = true
    @Environment(\.scenePhase) private var scenePhase
    @EnvironmentObject private var notifications: NotificationTapDelegate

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
            .sheet(isPresented: $navigation.usageOpen) { LiveUsageSheet(store: app.usage) }
            .sheet(item: $navigation.newSession) { model in
                NewSessionSheet(model: model) { hostId, sessionId in
                    navigation.open(hostId: hostId, session: sessionId, agent: false)
                    Task { await PushNotifications.shared.askIfNeeded() }
                }
            }
            .focusedSceneValue(\.shellKeys, keys)
            .overlay(alignment: .top) {
                OPToastOverlay(center: app.toasts)
                    .padding(.top, geometry.safeAreaInsets.top + OPSize.bar
                        + (app.waiting(excluding: navigation.openSession).isEmpty ? 0 : 32))
                    .ignoresSafeArea()
            }
        }
        .onAppear {
            if !restoredNavigation {
                let account = app.account() ?? ""
                if savedNavigationAccount == account, !savedNavigation.isEmpty {
                    navigation.saved = savedNavigation
                } else {
                    savedNavigation = Data()
                    savedNavigationAccount = account
                }
                restoredNavigation = true
            }
            openNotification()
        }
        .onChange(of: notifications.pending) { openNotification() }
        .onAppear { _ = HardwareKeyboard.shared }
        .onChange(of: navigation.saved) { _, data in
            savedNavigation = data
            savedNavigationAccount = app.account() ?? ""
        }
        .onChange(of: app.activity.rows) { _, _ in
            app.noticeTransitions(open: navigation.openSession, navigation: navigation)
            PushNotifications.shared.setBadge(app.badge(agents: false) + app.badge(agents: true))
        }
        .onChange(of: navigation.openSession?.sessionId) { _, sessionId in
            if let sessionId { PushNotifications.shared.clear(sessionId: sessionId) }
        }
        .onChange(of: scenePhase, initial: true) { _, phase in
            AppPresence.shared.set(active: phase == .active, relay: app.transport.relay)
            if phase == .active {
                app.resume()
                Task { await PushNotifications.shared.start(relay: app.transport.relay) }
                openNotification()
            } else if phase == .background { app.pause() }
        }
    }

    private func openNotification() {
        guard restoredNavigation, scenePhase == .active, let tap = notifications.pending else { return }
        notifications.pending = nil
        let row = app.activity.rows.first { $0.hostId == tap.hostId && $0.session.id == tap.sessionId }
        navigation.newSession = nil
        navigation.usageOpen = false
        navigation.open(hostId: tap.hostId, session: tap.sessionId,
                        agent: row.map { $0.session.agent != nil } ?? tap.fromAgent, requestId: tap.requestId)
    }
}

extension RootShell {
    private var keys: ShellKeys {
        let navigation = navigation, app = app
        let modal = navigation.usageOpen || navigation.newSession != nil
        let refreshable: Bool = switch navigation.path.last {
        case nil: navigation.selection != .preferences
        case .machine: true
        default: false
        }
        var keys = ShellKeys(go: { navigation.show($0) })
        guard !modal else { return keys }
        if (app.activity.machines?.online ?? 0) > 0 {
            keys.newSession = { navigation.newSession = NewSessionModel(app: app) }
        }
        if navigation.canGoBack { keys.back = { navigation.back() } }
        if navigation.canGoForward { keys.forward = { navigation.forward() } }
        if refreshable {
            keys.refresh = {
                if navigation.path.isEmpty, [.activity, .agents].contains(navigation.selection) {
                    Task { await app.activity.load() }
                } else {
                    navigation.refreshes += 1
                }
            }
        }
        return keys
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
                    .ignoresSafeArea(.container, edges: .bottom)
                    .background(c.sidebar.ignoresSafeArea())
                    .overlay(alignment: .trailing) { Rectangle().fill(c.border).frame(width: 1).ignoresSafeArea() }
                    .geometryGroup()
                    .transition(reduceMotion ? .opacity : .move(edge: .leading))
                    .accessibilityAddTraits(.isModal)
            }
        }
        .sessionPeekLayer()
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
            NavigationContent(app: app, navigation: navigation, inDrawer: false, rail: !sidebarVisible) {
                withAnimation(OPMotion.sidebar) { sidebarVisible.toggle() }
            }
            .frame(width: sidebarVisible ? OPSize.sidebar : OPSize.sidebarCollapsed)
            .ignoresSafeArea(.keyboard)
            .background(c.sidebar.ignoresSafeArea())
            .overlay(alignment: .trailing) { Rectangle().fill(c.border).frame(width: 1).ignoresSafeArea() }
            NavigationStack(path: $navigation.path) {
                RootScreen(destination: navigation.selection, app: app, navigation: navigation)
                    .needsYouStrip(app: app, navigation: navigation)
                    .navigationDestination(for: Route.self) {
                        RouteScreen(route: $0, app: app, navigation: navigation)
                            .needsYouStrip(app: app, navigation: navigation)
                    }
            }
        }
        .sessionPeekLayer()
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
                    navigation.open(hostId: first.hostId, session: first.session.id, agent: first.session.agent != nil,
                                    requestId: first.session.pendingRequest?.id)
                } label: {
                    HStack(spacing: 8) {
                        Circle().fill(c.warning).frame(width: OPSize.dot, height: OPSize.dot).pulsing()
                        Text(first.title).fontWeight(.semibold).foregroundStyle(c.foreground).lineLimit(1)
                        Text(first.machine).foregroundStyle(c.mutedForeground).lineLimit(1).layoutPriority(-1)
                        Spacer(minLength: 4)
                        HStack(spacing: 4) {
                            if waiting.count > 1 {
                                Text("+\(waiting.count - 1)").opFont(.caption2).monospacedDigit()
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
                    .background(c.background)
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

/// Who is signed in, and the way out: the first thing in Preferences.
struct AccountSection: View {
    let app: AppModel
    @Environment(Auth.self) private var auth: Auth?
    @Environment(\.op) private var c
    @State private var confirming = false
    @State private var deleting = false

    private var dev: Bool { auth?.state == .dev }

    var body: some View {
        OPFormSection(title: "Account") {
            OPSettingsCard {
                HStack(spacing: 12) {
                    Text(dev ? "LS" : Self.initials(auth?.name))
                        .opFont(.overline).textCase(nil)
                        .foregroundStyle(c.mutedForeground)
                        .frame(width: 32, height: 32)
                        .background(c.elevated, in: Circle())
                    VStack(alignment: .leading, spacing: 1) {
                        Text(dev ? "Local server" : auth?.name ?? "Signed in").opFont(.calloutMedium).foregroundStyle(c.foreground)
                            .lineLimit(1)
                        Text(dev ? "No sign-in" : auth?.email ?? "").opFont(.footnote).foregroundStyle(c.mutedForeground)
                            .lineLimit(1)
                    }
                    Spacer(minLength: 8)
                    if let auth, auth.state == .signedIn {
                        Button("Sign out") {
                            app.preferences.clear()
                            Task { await auth.signOut() }
                        }
                        .opStyle(.dangerOutline, size: .small)
                    }
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
                .accessibilityElement(children: .combine)
            }
            if auth?.state == .signedIn {
                Button(deleting ? "Deleting account…" : "Delete account") { confirming = true }
                    .opFont(.footnote)
                    .foregroundStyle(c.danger)
                    .disabled(deleting)
                    .padding(.horizontal, 16)
                    .padding(.top, 4)
            }
        }
        .alert("Delete your Outpost account?", isPresented: $confirming) {
            Button("Cancel", role: .cancel) {}
            Button("Delete account", role: .destructive) { delete() }
        } message: {
            Text("Your account, its devices and its GitHub link are removed, and you are signed out everywhere. This cannot be undone. Sessions stay on your machines.")
        }
    }

    private func delete() {
        guard let auth else { return }
        deleting = true
        Task {
            defer { deleting = false }
            do {
                try await app.transport.relay.deleteAccount()
                app.preferences.clear()
                await auth.signOut(remote: false)
            } catch let status as RelayStatusError where [404, 405, 503].contains(status.status) {
                app.toasts.show(OPToast(id: "delete-account", kind: .error, title: "This server cannot delete accounts yet."))
            } catch let status as RelayStatusError where status.status == 409 {
                app.toasts.show(OPToast(id: "delete-account", kind: .error, title: "Reconnect GitHub in Preferences, then try again."))
            } catch {
                app.toasts.show(OPToast(id: "delete-account", kind: .error, title: "The account was not deleted. Try again."))
            }
        }
    }

    static func initials(_ name: String?) -> String {
        let letters = (name ?? "").split(separator: " ").prefix(2).compactMap(\.first)
        return letters.isEmpty ? "U" : String(letters).uppercased()
    }
}
