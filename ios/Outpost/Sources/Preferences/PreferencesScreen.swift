import OutpostModel
import OutpostTransport
import SwiftUI

struct PreferencesScreen: View {
    let app: AppModel
    let navigation: AppNavigation
    @State private var mcp: MCPAccess
    @State private var github: GitHubIntegration
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.op) private var c

    init(app: AppModel, navigation: AppNavigation) {
        self.app = app
        self.navigation = navigation
        _mcp = State(initialValue: MCPAccess(app: app))
        _github = State(initialValue: GitHubIntegration { app.transport.relay })
    }

    var body: some View {
        PreferencesContent(preferences: app.preferences, mcp: mcp, toasts: app.toasts,
                           machineName: { host in
                               app.activity.hosts.first { $0.hostId == host.hostId }?.machine ?? host.name ?? host.hostId
                           },
                           account: AnyView(AccountSection(app: app)),
                           integrations: AnyView(Group {
                               GitHubSection(github: github, server: app.transport.server, toasts: app.toasts)
                               NotificationsSection(relay: app.transport.relay)
                           })) {
            #if DEBUG
            OPFormSection(title: "Developer") {
                OPSettingsCard {
                    Button { navigation.path.append(.canvasGallery) } label: {
                        OPSettingsRow(label: "Canvas gallery") { OPIcon.chevronRight.view(size: 12).foregroundStyle(c.faintForeground) }
                    }
                    .buttonStyle(OPRowButtonStyle())
                    Button { navigation.path.append(.machinesGallery) } label: {
                        OPSettingsRow(label: "Machines gallery") { OPIcon.chevronRight.view(size: 12).foregroundStyle(c.faintForeground) }
                    }
                    .buttonStyle(OPRowButtonStyle())
                    NavigationLink { PreferencesGallery(app: app) } label: {
                        OPSettingsRow(label: "Preferences gallery") { OPIcon.chevronRight.view(size: 12).foregroundStyle(c.faintForeground) }
                    }
                    .buttonStyle(OPRowButtonStyle())
                    NavigationLink { AgentsGallery() } label: {
                        OPSettingsRow(label: "Agents gallery") { OPIcon.chevronRight.view(size: 12).foregroundStyle(c.faintForeground) }
                    }
                    .buttonStyle(OPRowButtonStyle())
                    NavigationLink { UsageGallery() } label: {
                        OPSettingsRow(label: "Usage gallery") { OPIcon.chevronRight.view(size: 12).foregroundStyle(c.faintForeground) }
                    }
                    .buttonStyle(OPRowButtonStyle())
                }
            }
            #endif
        }
        .task { await github.load() }
        .onChange(of: scenePhase) { _, phase in if phase == .active { Task { await github.load() } } }
    }
}

/// The screen's sections, apart from where they read and save, so the gallery can draw states that are hard to reach live.
struct PreferencesContent<Developer: View>: View {
    let preferences: AccountPreferences
    let mcp: MCPAccess
    let toasts: ToastCenter
    var machineName: (RelayHost) -> String = { $0.name ?? $0.hostId }
    var account: AnyView?
    var integrations: AnyView?
    @ViewBuilder var developer: Developer

    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.op) private var c
    @AppStorage("outpost.appearance") private var appearance = "system"
    @State private var refused = 0

    var body: some View {
        PageScroll(maxWidth: OPSize.form) {
            if regular { OPPageHeader(title: "Preferences") { EmptyView() } }
            if let account { account }
            OPFormSection(title: "Appearance") {
                OPSettingsCard {
                    PickRow(label: "Mode", selection: $appearance,
                            options: [("system", "Match system"), ("dark", "Dark"), ("light", "Light")])
                }
                OPOptionCards(selection: binding(\.palette, key: "palette") { .string($0.rawValue) },
                              options: OutpostPalette.allCases, accessibilityLabel: "Palette") { option in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(option == .outpost ? "Outpost" : "Boring").opFont(.bodyMedium).foregroundStyle(c.foreground)
                        Text(option == .outpost ? "Sage and graphite" : "Black and white")
                            .opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1)
                    }
                }
            }
            OPFormSection(title: "New sessions start with") {
                OPSettingsCard {
                    PickRow(label: "Permissions", selection: binding(\.defaultMode, key: "defaultMode") { .string($0) },
                            options: PreferenceOptions.modes, tint: preferences.defaultMode == "full-access" ? c.danger : nil)
                    PickRow(label: "Agent", hint: preferences.defaultHarness == "lowest-usage" ? "Optimize subscription usage." : nil,
                            selection: binding(\.defaultHarness, key: "defaultHarness") { .string($0) }, options: PreferenceOptions.agents)
                }
            }
            OPFormSection(title: "Conversations") {
                OPSettingsCard {
                    SwitchRow(label: "Quiet mode", hint: "One line for each stretch of work.",
                              isOn: binding(\.quiet, key: "quiet") { .bool($0) })
                    SwitchRow(label: "Spicy status messages", isOn: binding(\.workPhrases, key: "workPhrases") { .bool($0) })
                    PickRow(label: "While the agent works",
                            hint: preferences.followUp == "queue" ? "Waits for the turn to end." : "Goes into the turn under way.",
                            selection: binding(\.followUp, key: "followUp") { .string($0) },
                            options: [("steer", "Steer it in"), ("queue", "Queue for after")])
                }
            }
            if let integrations { integrations }
            MCPSection(mcp: mcp, machineName: machineName, refused: refuse)
            if mcp.levelsOn { DeviceSecuritySection(mcp: mcp, machineName: machineName, toasts: toasts) }
            OPFormSection(title: "Help improve Outpost") {
                OPSettingsCard {
                    SwitchRow(label: "Report messages Outpost cannot show", hint: "Field names and types only, never what was said.",
                              isOn: binding(\.shapeTelemetry, key: "shapeTelemetry") { .bool($0) })
                }
            }
            developer
        }
        .sensoryFeedback(.error, trigger: refused)
        .task {
            await mcp.open()
        }
        .onChange(of: scenePhase) { _, phase in
            if phase == .active { Task { await mcp.open() } }
        }
    }

    private func refuse() {
        refused += 1
        toasts.show(OPToast(id: "preferences.refused", kind: .error, title: "That could not be saved."))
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

enum PreferenceOptions {
    static let modes = [("full-access", "Full access"), ("auto", "Auto"), ("accept-edits", "Accept edits"), ("ask", "Ask")]
    static let agents = [("claude", "Claude Code"), ("codex", "Codex"), ("lowest-usage", "Most headroom")]
}

// MARK: - Outpost MCP

private struct MCPSection: View {
    let mcp: MCPAccess
    let machineName: (RelayHost) -> String
    let refused: () -> Void
    @State private var confirmFullAccess = false
    @Environment(\.op) private var c

    var body: some View {
        let setting = mcp.setting
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Text("Outpost MCP").opFont(.footnoteMedium).foregroundStyle(c.mutedForeground).accessibilityAddTraits(.isHeader)
                if mcp.busy { ProgressView().controlSize(.mini).tint(c.mutedForeground) }
            }
            OPSettingsCard {
                SwitchRow(label: "Allow MCP", hint: "MCP clients you sign in with can reach your machines.",
                          isOn: Binding(get: { setting.enabled }, set: { on in
                              change(enabled: on, steer: on && setting.steer, fullAccess: on && setting.fullAccess == true)
                          }))
                    .disabled(mcp.busy)
                SwitchRow(label: "Allow steering", hint: setting.steer ? "Can start, message, answer and stop sessions." : "Read only.",
                          isOn: Binding(get: { setting.steer }, set: { on in
                              change(enabled: true, steer: on, fullAccess: on && setting.fullAccess == true)
                          }))
                    .disabled(mcp.busy || !setting.enabled)
            }
            if mcp.levelsOn {
                let unapplied = (mcp.hosts ?? []).compactMap { host -> String? in
                    let status = mcp.status[host.hostId] ?? .checking
                    return status.tone == .danger ? "\(machineName(host)): \(status.text)" : nil
                }
                if !unapplied.isEmpty {
                    Text(unapplied.joined(separator: " · ")).opFont(.footnote).foregroundStyle(c.danger)
                }
            } else {
                OPSettingsCard { machines }
                Text("Applies to all your machines, including ones you add later.")
                    .opFont(.footnote).foregroundStyle(c.faintForeground)
            }
            Text("Danger zone").opFont(.footnoteMedium).foregroundStyle(c.danger).accessibilityAddTraits(.isHeader)
                .padding(.top, 12)
            SwitchRow(label: "Allow full access",
                      hint: setting.steer ? "Sessions MCP starts can run commands and edit files without asking. The key is as good as a shell."
                                          : "Turn on Allow steering first.",
                      isOn: Binding(get: { setting.fullAccess == true }, set: { on in
                          if on { confirmFullAccess = true } else { change(enabled: true, steer: true, fullAccess: false) }
                      }))
                .disabled(mcp.busy || !setting.steer)
                .overlay(RoundedRectangle(cornerRadius: OPRadius.lg).strokeBorder(c.danger.opacity(0.6), lineWidth: 1))
        }
        .confirmationDialog("Allow full access?", isPresented: $confirmFullAccess, titleVisibility: .visible) {
            Button("Allow full access", role: .destructive) { change(enabled: true, steer: true, fullAccess: true) }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("MCP clients you sign in with, such as claude.ai, can start sessions that run any command and change any file on your machines without asking. Anyone with the key can do the same.")
        }
    }

    @ViewBuilder private var machines: some View {
        if let error = mcp.loadError {
            placeholder("Your machines could not be loaded: \(error)", color: c.danger)
        } else if let hosts = mcp.hosts {
            if hosts.isEmpty {
                placeholder("No machines yet.", color: c.mutedForeground)
            } else {
                ForEach(hosts, id: \.hostId) { host in
                    let status = mcp.status[host.hostId] ?? .checking
                    HStack(spacing: 12) {
                        Text(machineName(host)).opFont(.calloutMedium).foregroundStyle(c.foreground).lineLimit(1)
                        Spacer(minLength: 8)
                        Text(status.text).opFont(.footnote).foregroundStyle(status.tone.color(c))
                            .lineLimit(1).truncationMode(.tail)
                            .frame(maxWidth: 220, alignment: .trailing)
                    }
                    .padding(.horizontal, 16)
                    .frame(minHeight: 40)
                    .accessibilityElement(children: .combine)
                }
            }
        } else {
            placeholder("Loading machines…", color: c.mutedForeground)
        }
    }

    private func placeholder(_ text: String, color: Color) -> some View {
        Text(text).opFont(.callout).foregroundStyle(color)
            .frame(maxWidth: .infinity, minHeight: 40, alignment: .leading)
            .padding(.horizontal, 16)
    }

    private func change(enabled: Bool, steer: Bool, fullAccess: Bool = false) {
        Task {
            do { try await mcp.change(enabled: enabled, steer: steer, fullAccess: fullAccess) } catch { refused() }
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
        OPFormSection(title: "Device security") {
            OPSettingsCard {
                if let hosts = mcp.hosts, !hosts.isEmpty {
                    ForEach(hosts, id: \.hostId) { row($0) }
                } else {
                    Text(mcp.hosts == nil ? "Loading machines…" : "No machines yet.").opFont(.callout).foregroundStyle(c.mutedForeground)
                        .frame(maxWidth: .infinity, minHeight: 40, alignment: .leading).padding(.horizontal, 16)
                }
            }
            Text("What each machine's agents can do on your other machines.").opFont(.footnote).foregroundStyle(c.faintForeground)
            Text("Activity").opFont(.footnoteMedium).foregroundStyle(c.mutedForeground).accessibilityAddTraits(.isHeader)
                .padding(.top, 8)
            activity
        }
        .confirmationDialog(asking.map { "Give \(machineName($0.host)) \($0.level.name) access?" } ?? "",
                            isPresented: Binding(get: { asking != nil }, set: { if !$0 { asking = nil } }),
                            titleVisibility: .visible, presenting: asking) { ask in
            Button("Set to \(ask.level.name)", role: .destructive) { apply(ask.host, ask.level) }
            Button("Cancel", role: .cancel) {}
        } message: { ask in
            Text(ask.level.danger ?? "")
        }
        .task {
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(10))
                await mcp.loadEvents()
            }
        }
    }

    private func row(_ host: RelayHost) -> some View {
        let level = MachineLevel(rawValue: host.level ?? "") ?? .view
        let note = host.access.flatMap(MachineLevel.note)
        return HStack(spacing: 10) {
            Circle().fill(host.online ? c.success : c.faintForeground.opacity(0.5)).frame(width: 6, height: 6)
                .accessibilityLabel(host.online ? "Online" : "Offline")
            Text(machineName(host)).opFont(.calloutMedium).foregroundStyle(c.foreground).lineLimit(1)
            Spacer(minLength: 8)
            VStack(alignment: .trailing, spacing: 1) {
                Menu {
                    Button { choose(host, .view, from: level) } label: { Text("View"); Text(MachineLevel.view.hint) }
                    Section("Danger zone") {
                        ForEach([MachineLevel.steer, .terminal], id: \.self) { l in
                            Button { choose(host, l, from: level) } label: { Text(l.name); Text(l.hint) }
                        }
                    }
                } label: {
                    HStack(spacing: 3) {
                        Text(level.name).opFont(.callout)
                        OPIcon.chevronsUpDown.view(size: 10)
                    }
                    .foregroundStyle(level == .view ? c.foreground : c.warning)
                    .contentShape(Rectangle())
                }
                .accessibilityLabel("Access for \(machineName(host)): \(level.name)")
                if let note {
                    Text(note).opFont(.caption).foregroundStyle(host.access == "changed" ? c.warning : c.mutedForeground).lineLimit(1)
                }
            }
        }
        .padding(.horizontal, 16)
        .frame(minHeight: 44)
    }

    @ViewBuilder private var activity: some View {
        OPSettingsCard {
            if let events = mcp.events, !events.isEmpty {
                ForEach(Array(events.enumerated()), id: \.offset) { _, event in eventRow(event) }
            } else if mcp.events != nil {
                VStack(alignment: .leading, spacing: 2) {
                    Text("No activity yet").opFont(.calloutMedium).foregroundStyle(c.foreground)
                    Text("Calls between your machines show here.").opFont(.footnote).foregroundStyle(c.mutedForeground)
                }
                .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 16).padding(.vertical, 10)
            } else {
                Text(mcp.eventsFailed ? "Could not load activity" : "Loading…").opFont(.callout)
                    .foregroundStyle(mcp.eventsFailed ? c.danger : c.mutedForeground)
                    .frame(maxWidth: .infinity, minHeight: 40, alignment: .leading).padding(.horizontal, 16)
            }
        }
    }

    private func eventRow(_ event: AccessEvent) -> some View {
        let allowed = event.outcome == "allowed"
        let reason = event.outcome.hasPrefix("refused:") ? " (\(event.outcome.dropFirst(8)))" : ""
        return VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                Text("\(name(event.source)) → \(name(event.target))").opFont(.footnoteMedium).foregroundStyle(c.foreground).lineLimit(1)
                Spacer(minLength: 8)
                Text(RelativeTime.short(event.at)).opFont(.monoTiny).foregroundStyle(c.faintForeground)
            }
            HStack(spacing: 6) {
                Text(event.method + (event.count > 1 ? " ×\(event.count)" : "")).opFont(.monoSmall).foregroundStyle(c.mutedForeground)
                    .lineLimit(1).truncationMode(.middle)
                Spacer(minLength: 8)
                Text(allowed ? "Allowed" : "Refused\(reason)").opFont(.caption)
                    .foregroundStyle(allowed ? c.success : c.danger)
                    .padding(.horizontal, 6).padding(.vertical, 1)
                    .overlay(Capsule().strokeBorder((allowed ? c.success : c.danger).opacity(0.5)))
            }
        }
        .padding(.horizontal, 16).padding(.vertical, 8)
        .accessibilityElement(children: .combine)
    }

    private func name(_ hostId: String) -> String {
        mcp.hosts?.first { $0.hostId == hostId }.map(machineName) ?? hostId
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
    case view, steer, terminal

    var name: String { rawValue.capitalized }
    var rank: Int { Self.allCases.firstIndex(of: self) ?? 0 }

    var hint: String {
        switch self {
        case .view: "Read sessions, folders and status"
        case .steer: "Start and drive sessions"
        case .terminal: "Terminals and files too"
        }
    }

    var danger: String? {
        switch self {
        case .view: nil
        case .steer: "This machine's agents can start and drive sessions on your other machines, including unsupervised full-access ones, and anything those sessions can reach."
        case .terminal: "This machine's agents can also open terminals and read and write files on your other machines."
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

// MARK: - Rows

/// The whole row opens the menu; the value is drawn in the app's type because the system Picker label is too big.
struct PickRow<Option: Hashable>: View {
    let label: String
    var hint: String?
    @Binding var selection: Option
    let options: [(Option, String)]
    var tint: Color?
    @Environment(\.op) private var c

    var body: some View {
        let value = options.first { $0.0 == selection }?.1 ?? ""
        Menu {
            Picker(label, selection: $selection) {
                ForEach(options, id: \.0) { Text($0.1).tag($0.0) }
            }
            .pickerStyle(.inline)
        } label: {
            SettingsLine(label: label, hint: hint) {
                HStack(spacing: 4) {
                    Text(value).opFont(.calloutMedium).lineLimit(1)
                    Image(systemName: "chevron.up.chevron.down").font(.system(size: 9))
                }
                .foregroundStyle(tint ?? c.foreground)
                .fixedSize()
            }
        }
        .buttonStyle(OPRowButtonStyle())
        .accessibilityLabel(label)
        .accessibilityValue(value)
        .sensoryFeedback(.selection, trigger: selection)
    }
}

/// The whole row toggles; the switch is a small outline rather than the system's 51 pt one.
struct SwitchRow: View {
    let label: String
    var hint: String?
    @Binding var isOn: Bool
    @Environment(\.isEnabled) private var enabled
    @Environment(\.op) private var c

    var body: some View {
        Button { isOn.toggle() } label: {
            SettingsLine(label: label, hint: hint) {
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
        .buttonStyle(OPRowButtonStyle())
        .accessibilityRepresentation { Toggle(label, isOn: $isOn) }
        .accessibilityHint(hint ?? "")
        .sensoryFeedback(.selection, trigger: isOn)
    }
}

private struct SettingsLine<Value: View>: View {
    let label: String
    var hint: String?
    @ViewBuilder var value: Value
    @Environment(\.isEnabled) private var enabled
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 16) {
                Text(label).opFont(.callout).foregroundStyle(c.mutedForeground).lineLimit(1)
                Spacer(minLength: 0)
                value
            }
            if let hint {
                Text(hint).opFont(.caption).foregroundStyle(c.faintForeground).lineLimit(1).minimumScaleFactor(0.9)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
        .contentShape(Rectangle())
    }
}
