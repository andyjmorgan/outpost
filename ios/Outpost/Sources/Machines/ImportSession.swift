import OutpostModel
import OutpostTransport
import OutpostWire
import SwiftUI

/// Picks a closed conversation a harness had on a machine, then imports it (the new session takes
/// it over) or forks it (a copy, the original left as it is).
@MainActor @Observable
final class ImportSessionModel {
    struct Backend {
        var list: @Sendable (SessionsImportableParams) async throws -> SessionsImportableResult
        var send: @Sendable (Command) async throws -> Void
        var defaultMode: @MainActor () async -> String
    }

    struct Attempt: Equatable {
        let key: String
        let sessionId: String
        let commandId: String
    }

    /// OpenCode has no importer yet.
    static let importers: [Harness] = [.claude, .codex, .gemini, .grok, .pi]
    static let searchDelay: Duration = .milliseconds(300)

    let machine: String
    let home: String?
    let choices: [Harness]
    private let tools: [Harness: ToolVersion]
    @ObservationIgnored private let backend: Backend
    @ObservationIgnored private let delay: Duration

    private(set) var harness: Harness?
    var search = "" { didSet { if search != oldValue { searchChanged() } } }
    private(set) var loading = false
    private(set) var result: SessionsImportableResult?
    private(set) var listError: String?
    var picked: String?
    private(set) var busy: Bool?
    private(set) var error: String?
    private(set) var mode: String?

    @ObservationIgnored private var asked = 0
    @ObservationIgnored private var pending: Task<Void, Never>?
    @ObservationIgnored private(set) var attempt: Attempt?

    init(machine: String, host: HostHelloParams?, grok: Bool, pi: Bool, backend: Backend, delay: Duration = searchDelay) {
        self.machine = machine
        home = host?.home
        self.backend = backend
        self.delay = delay
        var tools: [Harness: ToolVersion] = [:]
        tools[.claude] = host?.claude
        tools[.codex] = host?.codex
        if let t = host?.antigravity, !(t.permissionModes ?? []).isEmpty { tools[.gemini] = t }
        if grok, let t = host?.grok, !(t.permissionModes ?? []).isEmpty { tools[.grok] = t }
        // Pi needs its Labs switch and a CLI the machine can drive (one that offers modes).
        if pi, let t = host?.pi, !(t.permissionModes ?? []).isEmpty { tools[.pi] = t }
        self.tools = tools
        choices = Self.importers.filter { tools[$0] != nil }
    }

    static func offered(on: Bool, connected: Bool, scopes: Set<String>, capabilities: Set<String>) -> Bool {
        on && connected && scopes.contains("steer") && capabilities.contains("sessions.importable")
    }

    var sessions: [ImportableSession] { result?.sessions ?? [] }
    var chosen: ImportableSession? { sessions.first { $0.nativeId == picked && !$0.cwdMissing } }
    var canRun: Bool { chosen != nil && busy == nil && mode != nil }

    func load() async {
        mode = await backend.defaultMode()
    }

    func pick(_ h: Harness) {
        guard h != harness else { return }
        harness = h
        picked = nil
        error = nil
        result = nil
        listError = nil
        ask()
    }

    private func searchChanged() {
        guard harness != nil else { return }
        pending?.cancel()
        loading = true
        let delay = delay
        pending = Task { [weak self] in
            try? await Task.sleep(for: delay)
            guard !Task.isCancelled else { return }
            self?.ask()
        }
    }

    private func ask() {
        pending?.cancel()
        guard let harness else { return }
        asked += 1
        let n = asked
        loading = true
        let q = search.trimmingCharacters(in: .whitespacesAndNewlines)
        let params = SessionsImportableParams(harness: harness.rawValue, search: q.isEmpty ? nil : q)
        let list = backend.list
        Task { [weak self] in
            do {
                let got = try await list(params)
                guard let self, n == self.asked else { return }
                self.result = got
                self.listError = nil
                self.loading = false
            } catch {
                guard let self, n == self.asked else { return }
                self.result = nil
                self.listError = SessionScreenModel.describe(error)
                self.loading = false
            }
        }
    }

    /// The account's default permissions, never more than asked for: Plan falls back to Ask.
    static func resolve(_ requested: String, harness: Harness, tool: ToolVersion?) -> String? {
        let allowed = PermissionMode.allCases.filter { $0 != .plan && PermissionMode.offered($0, harness: harness.rawValue, permissionModes: tool?.permissionModes) }.map(\.id)
        let wanted = requested == "plan" ? "ask" : requested
        if allowed.contains(wanted) { return wanted }
        if allowed.contains("ask") { return "ask" }
        return allowed.first { $0 != "full-access" }
    }

    static func attempt(_ earlier: Attempt?, harness: Harness, from: ImportableSession, fork: Bool, mode: String?) -> Attempt {
        let key = [harness.rawValue, from.profile ?? "", from.nativeId, fork ? "fork" : "import", mode ?? ""].joined(separator: "\u{0}")
        if earlier?.key == key, let earlier { return earlier }
        return Attempt(key: key, sessionId: "ses_" + UUID().uuidString.lowercased(), commandId: UUID().uuidString.lowercased())
    }

    /// The new session's id once the machine has it; nil when it refused or did not answer.
    func run(fork: Bool) async -> String? {
        guard let chosen, let harness, busy == nil, let requested = mode else { return nil }
        busy = fork
        error = nil
        defer { busy = nil }
        let mode = Self.resolve(requested, harness: harness, tool: tools[harness])
        let a = Self.attempt(attempt, harness: harness, from: chosen, fork: fork, mode: mode)
        attempt = a
        var args: [String: JSONValue] = ["sessionId": .string(a.sessionId), "harness": .string(harness.rawValue),
                                         "nativeId": .string(chosen.nativeId)]
        if let profile = chosen.profile { args["profile"] = .string(profile) }
        if fork { args["fork"] = .bool(true) }
        if let mode { args["mode"] = .string(mode) }
        do {
            try await backend.send(Command(id: a.commandId, op: "session.import", args: .object(args)))
            attempt = nil
            return a.sessionId
        } catch let refused as OutpostTransport.RpcError {
            attempt = nil
            error = refused.message.isEmpty ? "The machine refused the import." : refused.message
        } catch {
            self.error = "The machine did not answer. It may have imported anyway: trying again repeats the same import."
        }
        return nil
    }
}

struct ImportSessionSheet: View {
    @State var model: ImportSessionModel
    let onImported: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: 0) {
                VStack(spacing: 0) {
                    agentRow
                    hairline
                    TextField("Search by title, or paste an id", text: $model.search)
                        .opFont(.footnote)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.search)
                        .frame(minHeight: 36)
                        .disabled(model.harness == nil)
                        .accessibilityLabel("Search")
                    hairline
                }
                .padding(.horizontal, 16)
                rows
                if let error = model.error {
                    HStack(alignment: .top, spacing: 8) {
                        Image(systemName: "exclamationmark.triangle").font(.system(size: 12))
                        Text(error).opFont(.footnote).fixedSize(horizontal: false, vertical: true)
                        Spacer(minLength: 0)
                    }
                    .foregroundStyle(c.danger)
                    .padding(.horizontal, 16).padding(.vertical, 8)
                }
                actions
            }
            .background(c.background)
            .navigationTitle("Import a session")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }.tint(c.foreground).disabled(model.busy != nil)
                }
            }
            .toolbarBackground(c.background, for: .navigationBar)
        }
        .interactiveDismissDisabled(model.busy != nil)
        .presentationDragIndicator(.visible)
        .task { await model.load() }
    }

    private var hairline: some View { Rectangle().fill(c.border).frame(height: 1) }

    private var agentRow: some View {
        HStack(spacing: 10) {
            Text(model.machine).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1)
            Spacer(minLength: 8)
            Menu {
                Picker("Agent", selection: Binding(get: { model.harness }, set: { if let h = $0 { model.pick(h) } })) {
                    ForEach(model.choices, id: \.self) { h in
                        Label { Text(h.displayName) } icon: { Image(h.mark) }.tag(Optional(h))
                    }
                }
                .pickerStyle(.inline)
            } label: {
                HStack(spacing: 5) {
                    if let h = model.harness {
                        Image(h.mark).resizable().scaledToFit().frame(width: 13, height: 13)
                    }
                    Text(model.harness?.displayName ?? "Agent").opFont(.footnoteMedium).lineLimit(1)
                    Image(systemName: "chevron.up.chevron.down").font(.system(size: 9))
                }
                .foregroundStyle(model.harness == nil ? c.mutedForeground : c.foreground)
                .contentShape(Rectangle().inset(by: -8))
            }
            .disabled(model.choices.isEmpty || model.busy != nil)
            .accessibilityLabel("Agent")
        }
        .frame(minHeight: 36)
    }

    @ViewBuilder private var rows: some View {
        if model.harness == nil {
            note(model.choices.isEmpty ? "No agent on this machine can import." : "Choose an agent.")
        } else if let result = model.result {
            HStack {
                Text("\(result.sessions.count) closed")
                Spacer()
                if model.loading {
                    ProgressView().controlSize(.mini)
                } else if result.live > 0 {
                    Text("\(result.live) open elsewhere, hidden")
                }
            }
            .opFont(.caption).foregroundStyle(c.mutedForeground)
            .padding(.horizontal, 16).padding(.vertical, 8)
            if result.sessions.isEmpty {
                note("No closed sessions")
            } else {
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(result.sessions, id: \.nativeId) { s in
                            row(s)
                            Rectangle().fill(c.border).frame(height: 1).padding(.leading, 16)
                        }
                    }
                }
                .scrollDismissesKeyboard(.interactively)
            }
        } else if let error = model.listError {
            note(error, danger: true)
        } else {
            ProgressView().controlSize(.small).frame(maxWidth: .infinity).padding(.vertical, 32)
                .accessibilityLabel("Loading")
            Spacer(minLength: 0)
        }
    }

    private func note(_ text: String, danger: Bool = false) -> some View {
        VStack {
            Text(text).opFont(.footnote).foregroundStyle(danger ? c.danger : c.mutedForeground)
                .multilineTextAlignment(.center).padding(.vertical, 32).padding(.horizontal, 16)
            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func row(_ s: ImportableSession) -> some View {
        let selected = s.nativeId == model.picked && !s.cwdMissing
        let place = [PathText.tilde(s.cwd, home: model.home), s.branch].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
        return Button {
            UISelectionFeedbackGenerator().selectionChanged()
            model.picked = s.nativeId
        } label: {
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(s.title.isEmpty ? "Untitled" : s.title).opFont(.footnoteMedium).foregroundStyle(c.foreground).lineLimit(1)
                    Text(place).opFont(.monoSmall).foregroundStyle(c.mutedForeground).lineLimit(1).truncationMode(.head)
                }
                Spacer(minLength: 8)
                Text(s.cwdMissing ? "Folder gone" : RelativeTime.short(s.updatedAt))
                    .opFont(s.cwdMissing ? .caption : .monoSmall).foregroundStyle(c.mutedForeground)
                if selected {
                    OPIcon.check.view(size: 12).foregroundStyle(c.accent)
                }
            }
            .padding(.horizontal, 16)
            .frame(minHeight: 44)
            .background(selected ? c.elevated : .clear)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(s.cwdMissing || model.busy != nil)
        .opacity(s.cwdMissing ? 0.5 : 1)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private var actions: some View {
        HStack(spacing: 8) {
            Spacer()
            Button { run(fork: true) } label: { label("Fork", busy: model.busy == true) }
                .opStyle(.outline, size: .small)
                .disabled(!model.canRun)
            Button { run(fork: false) } label: { label("Import", busy: model.busy == false) }
                .opStyle(.accentOutline, size: .small)
                .disabled(!model.canRun)
        }
        .padding(16)
    }

    private func label(_ text: String, busy: Bool) -> some View {
        HStack(spacing: 6) {
            if busy { ProgressView().controlSize(.mini) }
            Text(text)
        }
    }

    private func run(fork: Bool) {
        Task {
            if let id = await model.run(fork: fork) {
                UINotificationFeedbackGenerator().notificationOccurred(.success)
                dismiss()
                onImported(id)
            } else if let error = model.error {
                UINotificationFeedbackGenerator().notificationOccurred(.error)
                AccessibilityNotification.Announcement(error).post()
            }
        }
    }
}
