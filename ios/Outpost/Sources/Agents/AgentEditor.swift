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
    @FocusState private var nameFocused: Bool

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                if model.tabbed {
                    OPSegmented(selection: $model.tab, options: AgentEditorModel.Tab.allCases) { Text($0.rawValue) }
                        .frame(maxWidth: 280)
                        .padding(.horizontal, 16).padding(.vertical, 8)
                        .accessibilityLabel("Agent settings")
                    AgentHairline()
                }
                GeometryReader { viewport in
                ScrollView {
                    VStack(alignment: .leading, spacing: 0) {
                        if model.tab == .profile, model.hasProfile {
                            AgentProfileFields(model: model, expanded: $expanded, nameFocused: $nameFocused)
                        } else if let state = model.schedule {
                            ScheduleFields(draft: $model.timing, state: state, saved: model.savedSchedule, offerCompact: model.offerCompact,
                                           removedWakes: model.removedWakes) {
                                model.removedWakes.append($0)
                            }
                        }
                        if let error = model.error {
                            Text(error).opFont(.footnote).foregroundStyle(c.danger).padding(.top, 12)
                                .accessibilityAddTraits(.updatesFrequently)
                        }
                    }
                    .padding(16)
                    .frame(minHeight: viewport.size.height, alignment: .top)
                    .disabled(model.busy)
                }
                .scrollDismissesKeyboard(.interactively)
                }
            }
            .background(c.background)
            .navigationTitle(model.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { toolbar }
            .navigationDestination(isPresented: $expanded) {
                StandingPromptEditor(prompt: $model.draft.prompt)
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
            if model.saving {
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

struct AgentHairline: View {
    @Environment(\.op) private var c
    var body: some View { Rectangle().fill(c.border).frame(height: 1) }
}

/// A hairline row: muted label on the left, the control on the right, an optional caption under it.
struct AgentLine<Value: View>: View {
    let label: String
    var hint: String?
    var hintDanger = false
    @ViewBuilder var value: Value
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 10) {
                Text(label).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1).layoutPriority(1)
                Spacer(minLength: 8)
                value
            }
            .frame(minHeight: 36)
            if let hint {
                Text(hint).opFont(.caption).foregroundStyle(hintDanger ? c.danger : c.faintForeground)
                    .frame(maxWidth: .infinity, alignment: .trailing)
                    .multilineTextAlignment(.trailing)
                    .padding(.bottom, 6)
            }
        }
    }
}

/// A menu's current value with the up-down chevron.
struct AgentMenuValue: View {
    let text: String
    var tint: Color?
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 4) {
            Text(text).opFont(.footnoteMedium).lineLimit(1)
            Image(systemName: "chevron.up.chevron.down").font(.system(size: 9))
        }
        .foregroundStyle(tint ?? c.foreground)
        .contentShape(Rectangle().inset(by: -8))
    }
}

struct AgentProfileFields: View {
    @Environment(\.colorScheme) private var scheme
    @Bindable var model: AgentEditorModel
    @Binding var expanded: Bool
    var nameFocused: FocusState<Bool>.Binding
    @Environment(\.op) private var c
    @Environment(\.horizontalSizeClass) private var sizeClass

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            AgentLine(label: "Name") { field("Navi", text: $model.draft.name).focused(nameFocused).textInputAutocapitalization(.words) }
            AgentHairline()
            AgentLine(label: "Job") { field("Release coordinator", text: $model.draft.job) }
            AgentHairline()
            machineRow
            AgentHairline()
            harnessRow
            AgentHairline()
            modelRow
            if !model.creating, !model.efforts.isEmpty {
                AgentHairline()
                effortRow
            }
            AgentHairline()
            AgentLine(label: "Permissions") {
                Menu {
                    Picker("Permissions", selection: Binding(get: { model.permission }, set: { model.setPermission($0) })) {
                        ForEach(model.permissions, id: \.self) { Text($0.label).tag($0) }
                    }
                    .pickerStyle(.inline)
                } label: {
                    if model.permissionChosen {
                        AgentMenuValue(text: model.permission.label, tint: model.permission == .fullAccess ? c.danger : nil)
                    } else {
                        AgentMenuValue(text: "Choose")
                    }
                }
                .accessibilityLabel("Permissions")
            }
            AgentHairline()
            AgentLine(label: "Icon URL", hint: model.draft.iconUrlValid ? nil : "Enter a URL", hintDanger: true) {
                HStack(spacing: 8) {
                    field("Optional", text: $model.draft.iconUrl)
                        .keyboardType(.URL).textContentType(.URL)
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                    OPAgentIcon(name: model.draft.name, url: URL(string: model.draft.iconUrl.trimmingCharacters(in: .whitespaces)), side: 16, iconColor: model.draft.iconColor)
                        .accessibilityHidden(true)
                }
            }
            if model.draft.trimmed.iconUrl.isEmpty || URL(string: model.draft.trimmed.iconUrl)?.isAgentSVG == true {
                AgentHairline()
                AgentLine(label: "Icon color") {
                    HStack {
                        if let color = model.draft.iconColor, !color.isEmpty {
                            Button("Reset") { model.draft.iconColor = "" }.buttonStyle(.plain)
                        }
                        ColorPicker("Icon color", selection: Binding(
                            get: { Color(agentHex: model.draft.iconColor) ?? (scheme == .dark ? OutpostColors.dark : OutpostColors.light).accent },
                            set: { if let hex = $0.agentHex { model.draft.iconColor = hex } }
                        ), supportsOpacity: false).labelsHidden()
                    }
                }
            }
            AgentHairline()
            prompt.padding(.top, 16)
        }
    }

    private func field(_ placeholder: String, text: Binding<String>) -> some View {
        TextField("", text: text, prompt: Text(placeholder).foregroundStyle(c.faintForeground))
            .opFont(.footnote).foregroundStyle(c.foreground)
            .multilineTextAlignment(.trailing)
            .submitLabel(.next)
            .accessibilityLabel(placeholder)
    }

    @ViewBuilder private var machineRow: some View {
        let name = model.machines.first { $0.id == model.draft.machine }?.name ?? "—"
        AgentLine(label: "Home machine") {
            if model.creating, model.machines.count > 1 {
                Menu {
                    Picker("Home machine", selection: Binding(get: { model.draft.machine }, set: { model.setMachine($0) })) {
                        ForEach(model.machines) { Text($0.name).tag($0.id) }
                    }
                    .pickerStyle(.inline)
                } label: {
                    AgentMenuValue(text: name)
                }
                .accessibilityLabel("Home machine")
            } else {
                Text(name).opFont(.footnoteMedium).foregroundStyle(model.creating ? c.foreground : c.mutedForeground).lineLimit(1)
            }
        }
    }

    @ViewBuilder private var harnessRow: some View {
        AgentLine(label: "Harness") {
            if model.creating {
                if model.harnesses.count > (sizeClass == .compact ? 2 : 3) {
                    Menu {
                        Picker("Harness", selection: Binding(get: { model.draft.harness }, set: { model.setHarness($0) })) {
                            ForEach(model.harnesses, id: \.self) { h in
                                Label { Text(Harness(h).displayName) } icon: { Image(Harness(h).mark) }.tag(h)
                            }
                        }
                        .pickerStyle(.inline)
                    } label: {
                        AgentMenuValue(text: model.harness.displayName)
                    }
                    .accessibilityLabel("Harness")
                } else {
                    OPSegmented(selection: Binding(get: { model.draft.harness }, set: { model.setHarness($0) }), options: model.harnesses) { h in
                        Image(Harness(h).mark).resizable().scaledToFit().frame(width: 13, height: 13)
                        Text(Harness(h).displayName).lineLimit(1)
                    }
                    .fixedSize()
                    .accessibilityLabel("Harness")
                }
            } else {
                HarnessName(harness: model.harness)
            }
        }
    }

    @ViewBuilder private var modelRow: some View {
        AgentLine(label: "Model") {
            if let models = model.models, models.isEmpty {
                TextField("", text: $model.draft.model, prompt: Text("Harness default").foregroundStyle(c.faintForeground))
                    .opFont(.monoSmall).multilineTextAlignment(.trailing)
                    .textInputAutocapitalization(.never).autocorrectionDisabled()
                    .accessibilityLabel("Model")
            } else if let models = model.models {
                let saved = model.draft.model
                let extra = !saved.isEmpty && !models.contains { $0.id == saved } ? [(saved, saved)] : []
                let options = [("", "Harness default")] + extra + models.map { ($0.id, $0.label) }
                Menu {
                    Picker("Model", selection: $model.draft.model) {
                        ForEach(options, id: \.0) { Text($0.1).tag($0.0) }
                    }
                    .pickerStyle(.inline)
                } label: {
                    AgentMenuValue(text: options.first { $0.0 == saved }?.1 ?? "Harness default")
                }
                .accessibilityLabel("Model")
            } else {
                ProgressView().controlSize(.mini)
            }
        }
    }

    private var effortRow: some View {
        let current = model.draft.effort
        let efforts = (current.isEmpty ? [] : [current]) + model.efforts.filter { $0 != current }
        let options = [("", "Harness default")] + efforts.map { ($0, EffortLabel.of($0)) }
        return AgentLine(label: "Reasoning") {
            Menu {
                Picker("Reasoning", selection: $model.draft.effort) {
                    ForEach(options, id: \.0) { Text($0.1).tag($0.0) }
                }
                .pickerStyle(.inline)
            } label: {
                AgentMenuValue(text: options.first { $0.0 == current }?.1 ?? "Harness default")
            }
            .accessibilityLabel("Reasoning")
        }
    }

    private var prompt: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text("Standing prompt").opFont(.footnoteMedium).foregroundStyle(c.foreground)
                Spacer()
                Button { expanded = true } label: {
                    Image(systemName: "arrow.up.left.and.arrow.down.right").font(.system(size: 12))
                }
                .opStyle(.ghost, size: .icon)
                .accessibilityLabel("Expand")
            }
            AgentTextArea(placeholder: "What should this agent do each time it wakes?", text: $model.draft.prompt, minHeight: 98)
                .accessibilityLabel("Standing prompt")
        }
    }
}

/// The web's textarea: elevated fill, hairline that turns accent while editing.
struct AgentTextArea: View {
    let placeholder: String
    @Binding var text: String
    var minHeight: CGFloat = 80
    @FocusState private var focused: Bool
    @Environment(\.op) private var c

    var body: some View {
        TextEditor(text: $text)
            .opFont(.footnote).foregroundStyle(c.foreground)
            .autocorrectionDisabled()
            .scrollContentBackground(.hidden)
            .focused($focused)
            .overlay(alignment: .topLeading) {
                if text.isEmpty {
                    Text(placeholder).opFont(.footnote).foregroundStyle(c.faintForeground)
                        .padding(.horizontal, 5).padding(.vertical, 8)
                        .allowsHitTesting(false)
                }
            }
            .padding(.horizontal, 5).padding(.vertical, 0)
            .frame(minHeight: minHeight, maxHeight: .infinity, alignment: .topLeading)
            .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.md))
            .opBorder(focused ? c.accent : c.border, radius: OPRadius.md)
            .contentShape(Rectangle())
            .onTapGesture { focused = true }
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
