import OutpostModel
import OutpostTransport
import SwiftUI

struct PreferencesScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @State private var mcp: MCPAccess
    @State private var github: GitHubIntegration
    @State private var labs: LabsFeatures
    @Environment(\.scenePhase) private var scenePhase

    init(app: AppModel, navigation: AppNavigation) {
        self.app = app
        self.navigation = navigation
        _mcp = State(initialValue: MCPAccess(app: app))
        _github = State(initialValue: GitHubIntegration { app.transport.relay })
        _labs = State(initialValue: LabsFeatures(relay: { app.transport.relay }, changed: { await app.refreshFeatures() }))
    }

    var body: some View {
        PreferencesContent(preferences: app.preferences, mcp: mcp, toasts: app.toasts, openCodeOn: app.transport.openCodeOn, piOn: app.transport.piOn,
                           delegates: app.inboxOn ? QuestionDelegates.choices(app.activity.rows) : nil,
                           delegatesLoaded: app.activity.loaded,
                           machineName: { host in
                               app.activity.hosts.first { $0.hostId == host.hostId }?.machine ?? host.name ?? host.hostId
                           },
                           account: { PreferencesAccountSection(app: app) },
                           integrations: {
                               GitHubSection(github: github, server: app.transport.server, toasts: app.toasts)
                               NotificationsSection(relay: app.transport.relay)
                               LabsSection(labs: labs, toasts: app.toasts)
                           }) {
            #if DEBUG
            Section("Developer") {
                NavigationLink("Canvas gallery", value: Route.canvasGallery)
                NavigationLink("Machines gallery", value: Route.machinesGallery)
                NavigationLink("Preferences gallery") { PreferencesGallery(app: app) }
                NavigationLink("Agents gallery") { AgentsGallery() }
                NavigationLink("Activity cards") { ActivityCardsGallery() }
                NavigationLink("Inbox gallery") { InboxGallery() }
                NavigationLink("Usage gallery") { UsageGallery() }
            }
            #endif
        }
        .task { await load() }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active { Task { await load() } }
        }
    }

    private func load() async {
        async let g: Void = github.load()
        async let l: Void = labs.load()
        _ = await (g, l)
    }
}

/// The screen's sections, apart from where they read and save, so the gallery can draw states that are hard to reach live.
struct PreferencesContent<Account: View, Integrations: View, Developer: View>: View {
    let preferences: AccountPreferences
    let mcp: MCPAccess
    let toasts: ToastCenter
    var openCodeOn = false
    var piOn = false
    /// The named agents that may decide a question handed to them; nil while Inbox is off.
    var delegates: [QuestionDelegates.Agent]? = nil
    var delegatesLoaded = true
    var machineName: (RelayHost) -> String = { $0.name ?? $0.hostId }
    @ViewBuilder var account: Account
    @ViewBuilder var integrations: Integrations
    @ViewBuilder var developer: Developer

    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.op) private var c
    @AppStorage("outpost.appearance") private var appearance = "system"
    @State private var refused = 0

    var body: some View {
        Form {
            if regular {
                Section {} header: { OPPageHeader(title: "Preferences") { EmptyView() }.textCase(nil) }
            }
            account
            Section("Appearance") {
                Picker("Mode", selection: $appearance) {
                    Text("Match system").tag("system")
                    Text("Dark").tag("dark")
                    Text("Light").tag("light")
                }
                .sensoryFeedback(.selection, trigger: appearance)
            }
            Section("New sessions start with") {
                Picker("Permissions", selection: binding(\.defaultMode, key: "defaultMode") { .string($0) }) {
                    ForEach(PreferenceOptions.modes, id: \.0) { Text($0.1).tag($0.0) }
                }
                .tint(preferences.defaultMode == "full-access" ? c.danger : nil)
                .sensoryFeedback(.selection, trigger: preferences.defaultMode)
                agentPicker
            }
            Section("Conversations") {
                Toggle(isOn: binding(\.quiet, key: "quiet") { .bool($0) }) {
                    Text("Quiet mode")
                    Text("One line for each stretch of work.")
                }
                Toggle("Spicy status messages", isOn: binding(\.workPhrases, key: "workPhrases") { .bool($0) })
                Picker(selection: binding(\.followUp, key: "followUp") { .string($0) }) {
                    Text("Steer it in").tag("steer")
                    Text("Queue for after").tag("queue")
                } label: {
                    Text("While the agent works")
                    Text(preferences.followUp == "queue" ? "Waits for the turn to end." : "Goes into the turn under way.")
                }
                .sensoryFeedback(.selection, trigger: preferences.followUp)
            }
            if let delegates { delegatePicker(delegates) }
            integrations
            MCPSection(mcp: mcp, machineName: machineName, refused: refuse)
            if mcp.levelsOn { DeviceSecuritySection(mcp: mcp, machineName: machineName, toasts: toasts) }
            Section("Help improve Outpost") {
                Toggle(isOn: binding(\.shapeTelemetry, key: "shapeTelemetry") { .bool($0) }) {
                    Text("Report messages Outpost cannot show")
                    Text("Field names and types only, never what was said.")
                }
            }
            developer
        }
        .outpostForm(c)
        .sensoryFeedback(.error, trigger: refused)
        .task {
            await mcp.open()
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active { Task { await mcp.open() } }
        }
    }

    @ViewBuilder private var agentPicker: some View {
        let agent = binding(\.defaultHarness, key: "defaultHarness") { .string($0) }
        let options = PreferenceOptions.agents(openCodeOn: openCodeOn, piOn: piOn)
        let shown = PreferenceOptions.shownAgent(preferences.defaultHarness, options: options)
        Picker(selection: Binding(get: { shown }, set: { agent.wrappedValue = $0 })) {
            ForEach(options.filter { $0.0 == "lowest-usage" }, id: \.0) { Text($0.1).tag($0.0) }
            Section {
                ForEach(options.filter { $0.0 != "lowest-usage" }, id: \.0) { Text($0.1).tag($0.0) }
            }
        } label: {
            Text("Agent")
            if shown == "lowest-usage" { Text("Optimize subscription usage.") }
        }
        .sensoryFeedback(.selection, trigger: shown)
    }

    /// The one named agent that may decide a question once it is handed one from Inbox. A saved agent whose machine is
    /// away stays in the menu, so opening Preferences never changes the choice by itself.
    private func delegatePicker(_ agents: [QuestionDelegates.Agent]) -> some View {
        let key = { (hostId: String, sessionId: String) in "\(hostId)\n\(sessionId)" }
        let saved = preferences.questionDelegate.map { key($0.hostId, $0.sessionId) } ?? ""
        let shared = { (name: String) in agents.filter { $0.name == name }.count > 1 }
        let choice = Binding(get: { saved }, set: { value in
            guard value != saved else { return }
            let parts = value.split(separator: "\n", maxSplits: 1).map(String.init)
            let next: JSONValue = parts.count == 2 ? .object(["hostId": .string(parts[0]), "sessionId": .string(parts[1])]) : .null
            Task {
                do { try await preferences.save(["questionDelegate": next]) } catch { refuse() }
            }
        })
        return Section {
            Picker(selection: choice) {
                Text("Nobody").tag("")
                ForEach(agents, id: \.sessionId) { agent in
                    Text(shared(agent.name) ? "\(agent.name) on \(agent.machine)" : agent.name).tag(key(agent.hostId, agent.sessionId))
                }
                if !saved.isEmpty, !agents.contains(where: { key($0.hostId, $0.sessionId) == saved }) {
                    Text(delegatesLoaded ? "An agent that is not online" : "Loading…").tag(saved)
                }
            } label: {
                Text("Decides for you")
                Text("Decides only the questions you hand it. Its answers are marked as its own.")
            }
            .sensoryFeedback(.selection, trigger: saved)
        } header: {
            Text("Inbox")
        }
    }

    private func refuse() {
        refused += 1
        toasts.show(OPToast(id: "preferences.refused", kind: .error, title: "That could not be saved"))
    }

    private func binding<T>(_ value: KeyPath<AccountPreferences, T>, key: String,
                            _ encode: @escaping (T) -> JSONValue) -> Binding<T> where T: Equatable {
        Binding(get: { preferences[keyPath: value] }, set: { new in
            guard new != preferences[keyPath: value] else { return }
            Task {
                do { try await preferences.save([key: encode(new)]) } catch { refuse() }
            }
        })
    }
}

/// Who is signed in, and the way out: the first thing in Preferences.
struct PreferencesAccountSection: View {
    let app: AppModel
    @Environment(Auth.self) private var auth: Auth?
    @State private var confirming = false
    @State private var deleting = false

    private var dev: Bool { auth?.state == .dev }

    var body: some View {
        Section {
            HStack(spacing: 12) {
                Text(dev ? "LS" : Self.initials(auth?.name))
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .frame(width: 32, height: 32)
                    .background(.fill.tertiary, in: Circle())
                VStack(alignment: .leading, spacing: 1) {
                    Text(dev ? "Local server" : auth?.name ?? "Signed in").lineLimit(1)
                    Text(dev ? "No sign-in" : auth?.email ?? "").font(.footnote).foregroundStyle(.secondary).lineLimit(1)
                }
            }
            .accessibilityElement(children: .combine)
            if let auth, auth.state == .signedIn {
                Button("Sign out", role: .destructive) {
                    app.preferences.clear()
                    Task { await auth.signOut() }
                }
                Button(deleting ? "Deleting account…" : "Delete account", role: .destructive) { confirming = true }
                    .disabled(deleting)
            }
        } header: {
            Text("Account")
                .alert("Delete your Outpost account?", isPresented: $confirming) {
                    Button("Cancel", role: .cancel) {}
                    Button("Delete account", role: .destructive) { delete() }
                } message: {
                    Text("Your account, its devices and its GitHub link are removed, and you are signed out everywhere. This cannot be undone. Sessions stay on your machines.")
                }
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

enum PreferenceOptions {
    static let modes = [("full-access", "Full access"), ("auto", "Auto"), ("accept-edits", "Accept edits"), ("ask", "Ask")]
    /// Every agent this app can start, then the most headroom. Harness is the one list: a harness
    /// added there is offered here too.
    static func agents(openCodeOn: Bool, piOn: Bool = false) -> [(String, String)] {
        [("lowest-usage", "Most headroom")] + Harness.allCases.filter { ($0 != .opencode || openCodeOn) && ($0 != .pi || piOn) }.map { ($0.rawValue, $0.displayName) }
    }

    /// The default agent as shown. One this app cannot start (Grok, saved on the web) shows as
    /// the most headroom, which is what a new session here gets.
    static func shownAgent(_ saved: String, options: [(String, String)]) -> String {
        options.contains { $0.0 == saved } ? saved : "lowest-usage"
    }
}

// MARK: - Outpost MCP

private struct MCPSection: View {
    let mcp: MCPAccess
    let machineName: (RelayHost) -> String
    let refused: () -> Void
    @State private var asking: Asking?
    @Environment(\.op) private var c

    private enum Asking { case save, apply }

    var body: some View {
        let setting = mcp.setting
        Section {
            Toggle(isOn: Binding(get: { setting.enabled }, set: { on in change(enabled: on, steer: on && setting.steer) })) {
                Text("Allow MCP")
                Text("MCP clients you sign in with can reach your machines.")
            }
            .disabled(mcp.busy)
            Toggle(isOn: Binding(get: { setting.steer }, set: { on in
                if on { asking = .save } else { change(enabled: true, steer: false) }
            })) {
                Text("Allow steering")
                Text(setting.steer ? "Can start, message, answer and stop sessions, full access included." : "Read only.")
            }
            .tint(c.danger)
            .disabled(mcp.busy || !setting.enabled)
            let waiting = mcp.waiting
            if !waiting.isEmpty {
                LabeledContent {
                    Button("Apply") {
                        if setting.steer { asking = .apply } else { Task { await mcp.applyWaiting(setting) } }
                    }
                    .disabled(mcp.busy)
                } label: {
                    Text("Not applied")
                    Text(waiting.map(machineName).joined(separator: ", "))
                }
            }
        } header: {
            HStack(spacing: 6) {
                Text("Outpost MCP")
                if mcp.busy { ProgressView().controlSize(.mini) }
            }
            .confirmationDialog("Allow steering?", isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } }),
                                titleVisibility: .visible) {
                Button("Allow", role: .destructive) {
                    let a = asking
                    asking = nil
                    if a == .apply { Task { await mcp.applyWaiting(MCPLevel(enabled: true, steer: true)) } } else { change(enabled: true, steer: true) }
                }
                Button("Cancel", role: .cancel) { asking = nil }
            } message: {
                Text("MCP clients can then run commands on your machines.")
            }
        } footer: {
            if mcp.levelsOn {
                let unapplied = (mcp.hosts ?? []).compactMap { host -> String? in
                    let status = mcp.shown(host.hostId)
                    return status.tone == .danger ? "\(machineName(host)): \(status.text)" : nil
                }
                if !unapplied.isEmpty {
                    Text(unapplied.joined(separator: " · ")).foregroundStyle(c.danger)
                }
            }
        }
        if !mcp.levelsOn {
            Section {
                machines
            } footer: {
                Text("Applies to all your machines, including ones you add later.")
            }
        }
    }

    @ViewBuilder private var machines: some View {
        if let error = mcp.loadError {
            Text("Your machines could not be loaded: \(error)").foregroundStyle(c.danger)
        } else if let hosts = mcp.hosts {
            if hosts.isEmpty {
                Text("No machines yet.").foregroundStyle(.secondary)
            } else {
                ForEach(hosts, id: \.hostId) { host in
                    let status = mcp.shown(host.hostId)
                    LabeledContent(machineName(host)) {
                        Text(status.text).foregroundStyle(status.tone.color(c)).lineLimit(1).truncationMode(.tail)
                    }
                    .accessibilityElement(children: .combine)
                }
            }
        } else {
            Text("Loading machines…").foregroundStyle(.secondary)
        }
    }

    private func change(enabled: Bool, steer: Bool) {
        Task {
            do { try await mcp.change(enabled: enabled, steer: steer) } catch { refused() }
        }
    }
}

// MARK: - Device security

/// What each machine's agents may do on the account's other machines, and what they did.
private struct DeviceSecuritySection: View {
    let mcp: MCPAccess
    let machineName: (RelayHost) -> String
    let toasts: ToastCenter
    @State private var asking: (host: RelayHost, level: MachineLevel)?
    @Environment(\.op) private var c

    var body: some View {
        Section {
            if let hosts = mcp.hosts, !hosts.isEmpty {
                ForEach(hosts, id: \.hostId) { row($0) }
            } else {
                Text(mcp.hosts == nil ? "Loading machines…" : "No machines yet.").foregroundStyle(.secondary)
            }
        } header: {
            Text("Device security")
        } footer: {
            Text("What each machine's agents can do on your other machines.")
                .confirmationDialog(asking.map { "Give \(machineName($0.host)) \($0.level.name) access?" } ?? "",
                                    isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } }),
                                    titleVisibility: .visible, presenting: asking) { ask in
                    Button("Set to \(ask.level.name)", role: .destructive) { apply(ask.host, ask.level) }
                    Button("Cancel", role: .cancel) {}
                } message: { ask in
                    Text(ask.level.danger ?? "")
                }
        }
    }

    private func row(_ host: RelayHost) -> some View {
        let level: MachineLevel = host.steers ? .steer : .view
        let state = [host.online ? nil : "Offline", host.access.flatMap(MachineLevel.note)].compactMap { $0 }
        return LabeledContent {
            Menu {
                Button { choose(host, .view, from: level) } label: { Text("View"); Text(MachineLevel.view.hint) }
                Section("Danger zone") {
                    Button { choose(host, .steer, from: level) } label: { Text(MachineLevel.steer.name); Text(MachineLevel.steer.hint) }
                }
            } label: {
                HStack(spacing: 4) {
                    Text(level.name)
                    Image(systemName: "chevron.up.chevron.down").imageScale(.small)
                }
                .foregroundStyle(level == .view ? Color.secondary : c.warning)
            }
            .accessibilityLabel("Access for \(machineName(host)): \(level.name)")
        } label: {
            Text(machineName(host))
            Text(state.isEmpty ? "Online" : state.joined(separator: " · "))
                .foregroundStyle(host.access == "changed" ? c.warning : Color.secondary)
        }
    }

    private func choose(_ host: RelayHost, _ next: MachineLevel, from current: MachineLevel) {
        if next == current, !(next == .view && host.access == "changed") { return }
        if next.rank > current.rank { asking = (host, next) } else { apply(host, next) }
    }

    private func apply(_ host: RelayHost, _ level: MachineLevel) {
        let name = machineName(host)
        Task {
            do {
                try await mcp.setLevel(host.hostId, to: level.rawValue)
            } catch {
                toasts.show(OPToast(id: "level.\(host.hostId)", kind: .error, title: "Could not set \(name) to \(level.name)",
                                    description: MCPAccess.refusal(error)))
            }
        }
    }
}

enum MachineLevel: String, CaseIterable {
    case view, steer

    var name: String { rawValue.capitalized }
    var rank: Int { Self.allCases.firstIndex(of: self) ?? 0 }

    var hint: String {
        switch self {
        case .view: "Read sessions, folders and status"
        case .steer: "Drive sessions, terminals and files"
        }
    }

    var danger: String? {
        switch self {
        case .view: nil
        case .steer: "This machine's agents can drive sessions, open terminals and read and write files on your other machines."
        }
    }

    static func note(_ access: String) -> String? {
        switch access {
        case "waiting": "Waiting for machine"
        case "update": "Update Outpost here"
        case "changed": "Key changed: reset to View"
        default: nil
        }
    }
}

/// The small outline switch, drawn only: whatever holds it does the toggling.
struct OutlineSwitch: View {
    let isOn: Bool
    @Environment(\.isEnabled) private var enabled
    @Environment(\.op) private var c

    var body: some View {
        Capsule()
            .strokeBorder(isOn ? c.accent : c.mutedForeground.opacity(0.6), lineWidth: 1)
            .frame(width: 30, height: 18)
            .overlay(alignment: isOn ? .trailing : .leading) {
                Circle().fill(isOn ? c.accent : c.mutedForeground).frame(width: 12, height: 12).padding(.horizontal, 3)
            }
            .animation(OPMotion.fast, value: isOn)
            .opacity(enabled ? 1 : 0.5)
    }
}
