import OutpostModel
import OutpostTransport
import SwiftUI

struct AgentEditorSheet: View {
    @Bindable var model: AgentEditorModel
    var onDeleted: () -> Void
    var onCreated: (String, String) -> Void
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c
    @State private var discard = false
    @State private var confirmDelete = false
    @State private var deleteFailed = false
    @State private var expanded = false
    @State private var browsing = false
    @FocusState private var nameFocused: Bool

    var body: some View {
        NavigationStack {
            Form {
                if model.tabbed {
                    Section {
                        Picker("Agent settings", selection: $model.tab) {
                            ForEach(AgentEditorModel.Tab.allCases, id: \.self) { Text($0.rawValue).tag($0) }
                        }
                        .pickerStyle(.segmented)
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                    }
                }
                if model.tab == .profile, model.hasProfile {
                    AgentProfileFields(model: model, expanded: $expanded, browsing: $browsing, nameFocused: $nameFocused)
                } else if let backend = model.namedBackend {
                    NamedSchedulesSection(backend: backend, host: model.hostId, session: model.id, enabled: model.namedSchedulesEnabled, compact: model.offerCompact)
                } else if let state = model.schedule {
                    ScheduleFields(draft: $model.timing, state: state, saved: model.savedSchedule, offerCompact: model.offerCompact,
                                   removedWakes: model.removedWakes) {
                        model.removedWakes.append($0)
                    }
                }
                if let error = model.error {
                    Section {
                        Text(error).foregroundStyle(c.danger)
                            .accessibilityAddTraits(.updatesFrequently)
                    }
                }
            }
            .disabled(model.busy)
            .outpostForm(c)
            .scrollDismissesKeyboard(.interactively)
            .navigationTitle(model.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { toolbar }
            .navigationDestination(isPresented: $expanded) {
                StandingPromptEditor(prompt: $model.draft.prompt)
            }
            .navigationDestination(isPresented: $browsing) {
                FolderPicker(folder: model.draft.cwd ?? "", home: model.agentHome, recents: model.recentFolders,
                             list: { try await model.listFolder($0, hidden: $1) }, createFolder: model.createFolder) { chosen in
                    model.draft.cwd = chosen
                    browsing = false
                }
                .id(model.hostId)
                .task(id: model.hostId) { await model.loadRecentFolders() }
            }
        }
        .presentationDetents([.large])
        .presentationSizing(.form)
        .interactiveDismissDisabled(model.busy || model.dirty)
        .onAppear { if model.creating { nameFocused = true } }
        .task(id: "\(model.draft.machine)\n\(model.draft.harness)") { await model.loadModels() }
        .onChange(of: model.error) { _, error in
            guard let error else { return }
            UINotificationFeedbackGenerator().notificationOccurred(.error)
            AccessibilityNotification.Announcement(error).post()
        }
        .confirmationDialog("Discard changes?", isPresented: $discard, titleVisibility: .visible) {
            Button("Discard Changes", role: .destructive) { dismiss() }
            Button("Keep Editing", role: .cancel) {}
        }
        .confirmationDialog("Delete \(model.agentName.isEmpty ? "this agent" : model.agentName)?",
                            isPresented: $confirmDelete, titleVisibility: .visible) {
            Button("Delete", role: .destructive) { remove() }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(AgentDeletion.message)
        }
        .alert("Couldn’t delete \(model.agentName)", isPresented: $deleteFailed) {
            Button("Try Again") { remove() }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(model.error ?? "")
        }
    }

    @ToolbarContentBuilder private var toolbar: some ToolbarContent {
        ToolbarItem(placement: .cancellationAction) {
            Button { model.dirty ? (discard = true) : dismiss() } label: { OPIcon.x.view(size: 14).foregroundStyle(c.mutedForeground) }
                .disabled(model.busy)
                .accessibilityLabel("Cancel")
                .keyboardShortcut(.cancelAction)
        }
        if model.deletable {
            ToolbarItem(placement: .primaryAction) {
                Button { confirmDelete = true } label: { OPIcon.trash2.view(size: 14).foregroundStyle(c.danger) }
                    .disabled(model.busy)
                    .accessibilityLabel("Delete agent")
                    .keyboardShortcut(.delete, modifiers: .command)
            }
        }
        ToolbarItem(placement: .confirmationAction) {
            if model.tab == .schedule && model.namedBackend != nil { EmptyView() } else if model.saving {
                ProgressView().controlSize(.small).accessibilityLabel("Saving…")
            } else {
                Button { save() } label: { OPIcon.check.view(size: 15).foregroundStyle(model.valid ? c.accent : c.faintForeground) }
                    .accessibilityLabel(model.confirmLabel)
                    .disabled(!model.valid || model.busy)
                    .keyboardShortcut(.return, modifiers: .command)
            }
        }
    }

    private func save() {
        Task {
            switch await model.save() {
            case .failed: break
            case .closed:
                dismiss()
            case .created(let hostId, let sessionId):
                UINotificationFeedbackGenerator().notificationOccurred(.success)
                dismiss()
                onCreated(hostId, sessionId)
            }
        }
    }

    private func remove() {
        Task {
            if await model.delete() {
                UINotificationFeedbackGenerator().notificationOccurred(.success)
                dismiss()
                onDeleted()
            } else {
                deleteFailed = true
            }
        }
    }
}

struct AgentProfileFields: View {
    @Environment(\.colorScheme) private var scheme
    @Bindable var model: AgentEditorModel
    @Binding var expanded: Bool
    @Binding var browsing: Bool
    var nameFocused: FocusState<Bool>.Binding
    @Environment(\.op) private var c

    var body: some View {
        Section {
            LabeledContent("Name") {
                TextField("Name", text: $model.draft.name, prompt: Text("Navi"))
                    .focused(nameFocused).textInputAutocapitalization(.words)
                    .multilineTextAlignment(.trailing)
            }
            LabeledContent("Job") {
                TextField("Job", text: $model.draft.job, prompt: Text("Release coordinator"))
                    .multilineTextAlignment(.trailing)
            }
        }
        Section {
            machineRow
            if let home = model.agentHome {
                LabeledContent("Working folder") {
                    HStack(spacing: 8) {
                        TextField("Working folder", text: Binding(get: { model.draft.cwd ?? "" }, set: { model.draft.cwd = $0 }),
                                  prompt: Text(home))
                            .textInputAutocapitalization(.never).autocorrectionDisabled()
                            .multilineTextAlignment(.trailing)
                        Button { browsing = true } label: {
                            OPIcon.folderOpen.view(size: 14).foregroundStyle(c.mutedForeground)
                                .frame(width: 28, height: 28)
                                .contentShape(Rectangle().inset(by: -8))
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Browse folders")
                    }
                }
                if let original = model.original, (model.draft.cwd == "" ? home : model.draft.cwd) != original.cwd {
                    Text("Changing folders starts a fresh CLI conversation. Your Outpost chat stays here.")
                        .font(.caption).foregroundStyle(.secondary)
                }
            }
            harnessRow
            modelRow
            if !model.creating, !model.efforts.isEmpty { effortRow }
            Picker("Permissions", selection: Binding(get: { model.permissionChosen ? model.permission : nil },
                                                     set: { if let p = $0 { model.setPermission(p) } })) {
                if !model.permissionChosen { Text("Choose").tag(PermissionMode?.none) }
                ForEach(model.permissions, id: \.self) { Text($0.label).tag(Optional($0)) }
            }
            .tint(model.permissionChosen && model.permission == .fullAccess ? c.danger : nil)
        }
        Section {
            LabeledContent("Icon URL") {
                HStack(spacing: 10) {
                    TextField("Icon URL", text: $model.draft.iconUrl, prompt: Text("Optional"))
                        .keyboardType(.URL).textContentType(.URL)
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                        .multilineTextAlignment(.trailing)
                    OPAgentIcon(name: model.draft.name, url: URL(string: model.draft.iconUrl.trimmingCharacters(in: .whitespaces)), side: 20, iconColor: model.draft.iconColor)
                        .accessibilityHidden(true)
                }
            }
            if model.draft.trimmed.iconUrl.isEmpty || URL(string: model.draft.trimmed.iconUrl)?.isAgentSVG == true {
                ColorPicker("Icon color", selection: Binding(
                    get: { Color(agentHex: model.draft.iconColor) ?? (scheme == .dark ? OutpostColors.dark : OutpostColors.light).mutedForeground },
                    set: { if let hex = $0.agentHex { model.draft.iconColor = hex } }
                ), supportsOpacity: false)
                if let color = model.draft.iconColor, !color.isEmpty {
                    Button("Reset icon color") { model.draft.iconColor = "" }
                }
            }
        } header: {
            Text("Icon")
        } footer: {
            if !model.draft.iconUrlValid { Text("Enter a URL").foregroundStyle(c.danger) }
        }
        Section {
            TextField("Standing prompt", text: $model.draft.prompt, prompt: Text("What should this agent do each time it wakes?"), axis: .vertical)
                .lineLimit(5...14)
                .autocorrectionDisabled()
            Button("Edit full screen") { expanded = true }
        } header: {
            Text("Standing prompt")
        }
    }

    @ViewBuilder private var machineRow: some View {
        if model.creating, model.machines.count > 1 {
            Picker("Home machine", selection: Binding(get: { model.draft.machine }, set: { model.setMachine($0) })) {
                ForEach(model.machines) { Text($0.name).tag($0.id) }
            }
        } else {
            LabeledContent("Home machine", value: model.machines.first { $0.id == model.draft.machine }?.name ?? "—")
        }
    }

    @ViewBuilder private var harnessRow: some View {
        if model.creating {
            Picker("Harness", selection: Binding(get: { model.draft.harness }, set: { model.setHarness($0) })) {
                ForEach(model.harnesses, id: \.self) { Text(Harness($0).displayName).tag($0) }
            }
        } else {
            LabeledContent("Harness", value: model.harness.displayName)
        }
    }

    @ViewBuilder private var modelRow: some View {
        if let models = model.models, models.isEmpty {
            TextField("Model", text: $model.draft.model, prompt: Text("Harness default"))
                .textInputAutocapitalization(.never).autocorrectionDisabled()
        } else if let models = model.models {
            let saved = model.draft.model
            let extra = !saved.isEmpty && !models.contains { $0.id == saved } ? [(saved, saved)] : []
            let options = [("", "Harness default")] + extra + models.map { ($0.id, $0.label) }
            Picker("Model", selection: $model.draft.model) {
                ForEach(options, id: \.0) { Text($0.1).tag($0.0) }
            }
        } else {
            LabeledContent("Model") { ProgressView() }
        }
    }

    private var effortRow: some View {
        let current = model.draft.effort
        let efforts = (current.isEmpty ? [] : [current]) + model.efforts.filter { $0 != current }
        let options = [("", "Harness default")] + efforts.map { ($0, EffortLabel.of($0)) }
        return Picker("Reasoning", selection: $model.draft.effort) {
            ForEach(options, id: \.0) { Text($0.1).tag($0.0) }
        }
    }
}

/// The standing prompt at full height; Back is Collapse.
struct StandingPromptEditor: View {
    @Binding var prompt: String
    @Environment(\.op) private var c

    var body: some View {
        TextEditor(text: $prompt)
            .opFont(.footnote)
            .foregroundStyle(c.foreground)
            .autocorrectionDisabled()
            .scrollContentBackground(.hidden)
            .padding(12)
            .background(c.background)
            .navigationTitle("Standing prompt")
            .navigationBarTitleDisplayMode(.inline)
            .accessibilityLabel("Standing prompt")
    }
}
