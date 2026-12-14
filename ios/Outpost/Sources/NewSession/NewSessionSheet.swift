import SwiftUI

struct NewSessionSheet: View {
    @State var model: NewSessionModel
    let onCreated: (String, String) -> Void
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c
    @Environment(\.horizontalSizeClass) private var sizeClass
    @State private var discard = false
    @State private var source: ImageSource?
    @State private var path = NavigationPath()
    @State private var promptFocused = false
    @State private var dictation = Dictation()
    @State private var scrollFrame = CGRect.zero
    @State private var keyboardTop: CGFloat?

    private var keyboardOverlap: CGFloat {
        guard let keyboardTop else { return 0 }
        return max(0, scrollFrame.maxY - keyboardTop)
    }

    var body: some View {
        NavigationStack(path: $path) {
            Group { if model.promptFirst { form } else { ScrollViewReader { proxy in
                ScrollView {
                    VStack(alignment: .leading, spacing: 0) {
                        if model.machines?.isEmpty == true {
                            callout("You have no machines yet. Add one from Machines.", danger: false)
                        }
                        rows.disabled(model.locked)
                        promptBlock.disabled(model.locked).padding(.top, 16)
                        if let error = model.linkError { callout(error, danger: true).padding(.top, 12) }
                        if let error = model.startError {
                            callout(error, danger: true).padding(.top, 12).id("startError")
                        }
                    }
                    .padding(16)
                }
                .scrollDismissesKeyboard(.interactively)
                // The sheet's scroll view doesn't move out of the keyboard's way by itself here.
                .contentMargins(.bottom, keyboardOverlap, for: .scrollContent)
                .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { scrollFrame = $0 }
                .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardWillChangeFrameNotification)) { note in
                    keyboardTop = (note.userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? CGRect)?.minY
                }
                .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardWillHideNotification)) { _ in keyboardTop = nil }
                .onChange(of: model.startError) { _, error in
                    if error != nil { withAnimation { proxy.scrollTo("startError") } }
                }
                .onChange(of: promptFocused) { _, focused in
                    if focused {
                        withAnimation(.easeInOut(duration: 0.2)) { model.promptFocused() }
                        reveal(proxy)
                    }
                }
                .onChange(of: model.fromGitHub) { if promptFocused { reveal(proxy) } }
            } } }
            .background(model.promptFirst ? Color.clear : c.background)
            .navigationTitle("New session")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { toolbar }
            .navigationDestination(for: String.self) { page in
                if page == "branches" {
                    BranchPicker(options: (model.githubBranches ?? []).map { ($0, $0) }, chosen: model.githubBase,
                                 pinnedNote: "Default") { model.githubBase = $0; model.resolve(); path.removeLast() }
                } else if page == "local-branches" {
                    BranchPicker(options: model.sources, chosen: model.source) { model.source = $0; model.resolve(); path.removeLast() }
                } else if page == "github" {
                    GitHubRepoPicker(model: model) { repo in
                        model.choose(repo: repo)
                        path.removeLast()
                    }
                } else {
                    FolderPicker(model: model) { chosen in
                        model.choose(folder: chosen)
                        path.removeLast()
                    }
                }
            }
        }
        .presentationDetents([.large])
        .interactiveDismissDisabled(model.locked || model.hasDraft)
        .confirmationDialog("Discard this session?", isPresented: $discard, titleVisibility: .visible) {
            Button("Discard", role: .destructive) { dismiss() }
            Button("Keep editing", role: .cancel) {}
        }
        .task { await model.load() }
        .task(id: model.hostId) { await model.connect() }
        .task(id: "\(model.connected)\(model.harness?.rawValue ?? "")\(model.preferencesLoaded):\(model.profile ?? "")") {
            await model.loadUsage()
            await model.loadModels()
        }
        .task(id: "\(model.fromGitHub)\(model.github?.connected == true)\(model.githubRepo)") { await model.loadBranches() }
        .task(id: "\(model.connected)\(model.folder)") {
            try? await Task.sleep(for: .milliseconds(200))
            guard !Task.isCancelled else { return }
            await model.readRepo()
        }
        .imagePickers($source, maxCount: 6) { data, type in await model.attach(data, type: type) }
    }

    @ToolbarContentBuilder private var toolbar: some ToolbarContent {
        ToolbarItem(placement: .cancellationAction) {
            Button { model.hasDraft ? (discard = true) : dismiss() } label: { OPIcon.x.view(size: 14).foregroundStyle(c.mutedForeground) }
                .disabled(model.busy)
                .accessibilityLabel("Cancel")
                .keyboardShortcut(.cancelAction)
        }
        ToolbarItem(placement: .confirmationAction) { createButton }
        if model.promptFirst {
            ToolbarItem(placement: .bottomBar) { permissionsMenu }
        }
    }

    @ViewBuilder private var createButton: some View {
        Group {
            if model.busy {
                ProgressView().controlSize(.small)
            } else {
                Button { create() } label: { OPIcon.check.view(size: 15).foregroundStyle(model.canCreate ? c.accent : c.faintForeground) }
                    .disabled(!model.canCreate)
                    .accessibilityLabel("Create")
                    .keyboardShortcut(.return, modifiers: .command)
            }
        }
    }

    // MARK: Prompt first

    private var workspaceShown: Binding<Bool> {
        Binding(get: { model.workspaceOpen || model.workspaceRequired },
                set: { open in if !model.workspaceRequired { model.workspaceOpen = open } })
    }

    private var form: some View {
        Form {
            if let problem = model.workspaceProblem {
                Section { Label(problem, systemImage: "exclamationmark.triangle").foregroundStyle(c.danger) }
            }
            Section {
                TextField("Name", text: $model.name, prompt: Text("Add name"))
                if let machines = model.machines, !machines.isEmpty {
                    Picker("Machine", selection: Binding(get: { model.hostId ?? "" }, set: { model.hostId = $0 })) {
                        ForEach(machines) { Text($0.label).tag($0.id) }
                    }
                } else {
                    LabeledContent("Machine", value: model.machines == nil ? "Finding…" : "None")
                }
                if model.groupsOffered {
                    Picker("Group", selection: $model.groupId) {
                        Text("Ungrouped").tag(String?.none)
                        ForEach(model.groups) { Text($0.name).tag(Optional($0.id)) }
                    }
                }
            }
            Section {
                if model.githubOffered {
                    Picker("Work in", selection: $model.origin.animation()) {
                        Text("Folder").tag(NewSessionModel.Origin.folder)
                        Text("GitHub").tag(NewSessionModel.Origin.github)
                    }
                    .pickerStyle(.segmented)
                    .listRowSeparator(.hidden)
                }
                DisclosureGroup(isExpanded: workspaceShown.animation()) {
                    if model.fromGitHub { githubFields } else { folderFields }
                } label: {
                    workspaceLabel
                }
            }
            Section {
                PromptField(text: $model.prompt, focused: $promptFocused, placeholder: "What would you like to work on?", font: .body,
                            lines: nil, submit: .onCommandReturn { if model.canCreate { create() } },
                            onImages: model.canAttach ? { images in
                                for (data, type) in images { Task { await model.attach(data, type: type) } }
                            } : nil)
                    .frame(minHeight: 160, alignment: .topLeading)
                if !model.attachments.isEmpty {
                    ScrollView(.horizontal) {
                        HStack(spacing: 8) { ForEach(model.attachments) { thumbnail($0) } }.padding(.vertical, 4)
                    }
                    .scrollIndicators(.hidden)
                }
                HStack(spacing: 16) {
                    Menu {
                        ForEach(ImageSource.available) { s in
                            Button { source = s } label: { Label(s.label, systemImage: s.symbol) }
                        }
                    } label: {
                        Label("Add image", systemImage: "photo.badge.plus")
                    }
                    .disabled(!model.canAttach)
                    Spacer()
                    DictationButton(text: $model.prompt, dictation: dictation).disabled(model.busy)
                }
            } footer: {
                if model.imageFailed {
                    Text("An image could not be sent to the machine. Remove it to start.").foregroundStyle(c.danger)
                }
            }
            Section {
                Picker("Agent", selection: Binding(get: { model.harness }, set: { if let h = $0 { model.pick(h) } })) {
                    if model.harness == nil { Text(model.info == nil ? "…" : "Choose").tag(Harness?.none) }
                    ForEach(model.candidates) { h in Text(h.name).tag(Optional(h)) }
                }
                .disabled(model.candidates.isEmpty)
                if let h = model.harness, !model.profiles(h).isEmpty {
                    Picker("Subscription", selection: Binding(get: { model.profile }, set: { model.pick(h, profile: $0) })) {
                        Text("Default sign-in").tag(String?.none)
                        ForEach(model.profiles(h), id: \.self) { Text($0).tag(Optional($0)) }
                    }
                }
                if model.modelsFailed {
                    TextField("Model", text: $model.model, prompt: Text("Default"))
                        .textInputAutocapitalization(.never).autocorrectionDisabled()
                } else if let models = model.models {
                    Picker("Model", selection: $model.model) {
                        if !model.automaticGemini { Text("Default").tag("") }
                        ForEach(models, id: \.id) { Text($0.label).tag($0.id) }
                    }
                } else {
                    LabeledContent("Model") { if model.usable { ProgressView() } else { Text("Default") } }
                }
            } footer: {
                Text(model.usageLine)
            }
            if let error = model.linkError { Section { Text(error).foregroundStyle(c.danger) } }
            if let error = model.startError { Section { Text(error).foregroundStyle(c.danger) } }
        }
        .disabled(model.locked)
        .scrollDismissesKeyboard(.interactively)
        .onChange(of: promptFocused) { _, focused in
            if focused { withAnimation { model.promptFocused() } }
        }
    }

    private var workspaceLabel: some View {
        let summary = model.workspaceSummary
        return VStack(alignment: .leading, spacing: 2) {
            Label(summary.place, systemImage: model.fromGitHub ? "chevron.left.forwardslash.chevron.right" : "folder")
                .lineLimit(1).truncationMode(.head)
            if !summary.branches.isEmpty {
                Text(summary.branches).font(.footnote).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
            }
        }
    }

    @ViewBuilder private var folderFields: some View {
        NavigationLink(value: "folder") {
            LabeledContent("Folder", value: folderText)
        }
        .disabled(!model.connected)
        if model.repoRoot != nil {
            Toggle("New worktree", isOn: $model.worktree.animation())
            if model.worktree {
                branchField
                NavigationLink(value: "local-branches") {
                    LabeledContent("Start from", value: model.sources.first { $0.value == model.source }?.label ?? "—")
                }
            }
        }
    }

    @ViewBuilder private var githubFields: some View {
        if model.github?.connected != true {
            Text(model.github?.needsReconnect == true
                 ? "GitHub needs a fresh sign-in\(model.github?.login.map { " for @\($0)" } ?? ""). Reconnect under Preferences → Integrations."
                 : "Connect GitHub under Preferences → Integrations.")
                .foregroundStyle(.secondary)
        } else {
            NavigationLink(value: "github") {
                LabeledContent("Repository", value: model.githubRepo.isEmpty ? "Choose" : model.githubRepo)
            }
            if !model.githubRepo.isEmpty {
                if model.githubBranches != nil {
                    NavigationLink(value: "branches") {
                        LabeledContent("Start from", value: model.githubBase.isEmpty ? "—" : model.githubBase)
                    }
                } else if let error = model.githubBranchError {
                    Text(error).foregroundStyle(c.danger)
                } else {
                    LabeledContent("Start from") { ProgressView() }
                }
                branchField
            }
        }
    }

    private var branchField: some View {
        VStack(alignment: .leading, spacing: 2) {
            TextField("New branch", text: $model.branch)
                .textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.asciiCapable)
            if !model.branchValid {
                Text("That is not a branch name git would take.").font(.footnote).foregroundStyle(c.danger)
            }
        }
    }

    private var permissionsMenu: some View {
        Picker(selection: $model.mode) {
            if model.mode.isEmpty { Text("Choose permissions").tag("") }
            ForEach(PermissionMode.allCases.filter { model.modes(model.harness).contains($0.id) }, id: \.id) {
                Text($0.label).tag($0.id)
            }
        } label: {
            Label(permission?.label ?? "Permissions", systemImage: "shield")
        }
        .pickerStyle(.menu)
        .foregroundStyle(permission == .fullAccess ? c.danger : c.foreground)
        .tint(permission == .fullAccess ? c.danger : c.foreground)
        .disabled(model.harness == nil || model.locked)
    }

    private func reveal(_ proxy: ScrollViewProxy) {
        Task {
            // After the keyboard, or the rows that just appeared, have taken their room.
            try? await Task.sleep(for: .milliseconds(350))
            withAnimation { proxy.scrollTo("prompt", anchor: .bottom) }
        }
    }

    private func create() {
        dictation.stop()
        Task {
            if let created = await model.create() {
                UINotificationFeedbackGenerator().notificationOccurred(.success)
                dismiss()
                onCreated(created.hostId, created.sessionId)
            } else if model.startError != nil {
                UINotificationFeedbackGenerator().notificationOccurred(.error)
                AccessibilityNotification.Announcement(model.startError ?? "").post()
            }
        }
    }

    // MARK: Rows

    private var rows: some View {
        VStack(spacing: 0) {
            machineRow
            hairline
            agentRow
            hairline
            if let h = model.harness, !model.profiles(h).isEmpty {
                line("Subscription") {
                    Menu {
                        Button("Default sign-in") { model.pick(h) }
                        ForEach(model.profiles(h), id: \.self) { name in
                            Button(name) { model.pick(h, profile: name) }
                        }
                    } label: { menuValue(model.profile ?? "Default sign-in") }
                }
                hairline
            }
            permissionsRow
            hairline
            if model.githubOffered {
                originRow
                hairline
            }
            if model.fromGitHub {
                githubRows
            } else {
                folderRow
                if model.repoRoot != nil {
                    hairline
                    worktreeRows
                }
            }
            hairline
            modelRow
            hairline
            nameRow
            hairline
        }
    }

    private var hairline: some View { Rectangle().fill(c.border).frame(height: 1) }

    private func line<V: View>(_ label: String, hint: String? = nil, hintDanger: Bool = false,
                               @ViewBuilder value: () -> V) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 10) {
                Text(label).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1).layoutPriority(1)
                Spacer(minLength: 8)
                value()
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

    private func menuValue(_ text: String, tint: Color? = nil, mono: Bool = false) -> some View {
        HStack(spacing: 4) {
            Text(text).opFont(mono ? .monoSmall : .footnoteMedium).lineLimit(1)
            Image(systemName: "chevron.up.chevron.down").font(.system(size: 9))
        }
        .foregroundStyle(tint ?? c.foreground)
        .contentShape(Rectangle().inset(by: -8))
    }

    @ViewBuilder private var machineRow: some View {
        if let machines = model.machines, machines.count > 1 {
            line("Machine") {
                Menu {
                    Picker("Machine", selection: Binding(get: { model.hostId ?? "" }, set: { model.hostId = $0 })) {
                        ForEach(machines) { Text($0.label).tag($0.id) }
                    }
                    .pickerStyle(.inline)
                } label: {
                    menuValue(machines.first { $0.id == model.hostId }?.label ?? "—")
                }
                .accessibilityLabel("Machine")
            }
        } else {
            line("Machine") {
                if let machines = model.machines {
                    HStack(spacing: 8) {
                        Text(machines.first?.label ?? "—").opFont(.footnoteMedium).foregroundStyle(c.foreground).lineLimit(1)
                        if !machines.isEmpty { Circle().fill(c.success).frame(width: 6, height: 6) }
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityValue(machines.isEmpty ? "" : "online")
                } else {
                    Text("Finding…").opFont(.footnote).foregroundStyle(c.mutedForeground)
                }
            }
        }
    }

    private var agentRow: some View {
        line("Agent", hint: model.usageLine) {
            if sizeClass == .compact { agentMenu } else { agentSegments }
        }
    }

    /// Three agents don't fit a phone's row as segments, so the phone gets the native picker.
    private var agentMenu: some View {
        Menu {
            Picker("Agent", selection: Binding(get: { model.harness }, set: { if let h = $0 { model.pick(h) } })) {
                ForEach(model.candidates) { h in
                    Label { Text(h.name) } icon: { Image(h.mark) }.tag(Optional(h))
                }
            }
            .pickerStyle(.inline)
        } label: {
            HStack(spacing: 5) {
                if let h = model.harness, model.info != nil {
                    Image(h.mark).resizable().scaledToFit().frame(width: 13, height: 13)
                }
                menuValue(model.info == nil ? "…" : model.harness?.name ?? "Choose")
            }
        }
        .disabled(model.candidates.isEmpty)
        .accessibilityLabel("Agent")
    }

    private var agentSegments: some View {
            HStack(spacing: 0) {
                ForEach(model.offeredHarnesses) { h in
                    let selected = model.harness == h && model.info != nil
                    Button {
                        UISelectionFeedbackGenerator().selectionChanged()
                        model.pick(h)
                    } label: {
                        HStack(spacing: 5) {
                            Image(h.mark).resizable().scaledToFit()
                                .frame(width: 13, height: 13)
                            Text(h.name).opFont(selected ? .footnoteMedium : .footnote).lineLimit(1)
                        }
                        .foregroundStyle(selected ? c.foreground : c.mutedForeground)
                        .padding(.horizontal, 8)
                        .frame(minHeight: 24)
                        .background(selected ? c.elevated : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
                        .contentShape(Rectangle().inset(by: -6))
                    }
                    .buttonStyle(.plain)
                    .disabled(!model.installed(h))
                    .opacity(model.info != nil && !model.installed(h) ? 0.4 : 1)
                    .accessibilityAddTraits(selected ? .isSelected : [])
                    .accessibilityHint(model.installed(h) ? "" : "Not installed on this machine")
                }
            }
            .padding(2)
            .opBorder(c.border, radius: OPRadius.md)
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Agent")
    }

    private var permission: PermissionMode? {
        PermissionMode.allCases.first { $0.id == model.mode }
    }

    private var permissionsRow: some View {
        line("Permissions", hint: permission?.hint) {
            Menu {
                Picker("Permissions", selection: $model.mode) {
                    if model.mode.isEmpty { Text("Choose permissions").tag("") }
                    ForEach(PermissionMode.allCases.filter { model.modes(model.harness).contains($0.id) }, id: \.id) {
                        Text($0.label).tag($0.id)
                    }
                }
                .pickerStyle(.inline)
            } label: {
                menuValue(permission?.label ?? "Choose permissions", tint: permission == .fullAccess ? c.danger : nil)
            }
            .disabled(model.harness == nil)
            .accessibilityLabel("Permissions")
        }
    }

    private var originRow: some View {
        line("Work in") {
            HStack(spacing: 0) {
                ForEach([NewSessionModel.Origin.folder, .github], id: \.self) { origin in
                    let selected = model.origin == origin
                    Button {
                        UISelectionFeedbackGenerator().selectionChanged()
                        withAnimation(.easeInOut(duration: 0.15)) { model.origin = origin }
                    } label: {
                        HStack(spacing: 5) {
                            if origin == .github {
                                OPIcon.github.view(size: 12)
                            }
                            Text(origin == .folder ? "Folder" : "GitHub").opFont(selected ? .footnoteMedium : .footnote).lineLimit(1)
                        }
                        .foregroundStyle(selected ? c.foreground : c.mutedForeground)
                        .padding(.horizontal, 8)
                        .frame(minHeight: 24)
                        .background(selected ? c.elevated : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
                        .contentShape(Rectangle().inset(by: -6))
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(selected ? .isSelected : [])
                }
            }
            .padding(2)
            .opBorder(c.border, radius: OPRadius.md)
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Work in")
        }
    }

    @ViewBuilder private var githubRows: some View {
        if model.github?.connected != true {
            callout(
                model.github?.needsReconnect == true
                    ? "GitHub needs a fresh sign-in\(model.github?.login.map { " for @\($0)" } ?? ""). Reconnect under Preferences → Integrations."
                    : "Connect GitHub under Preferences → Integrations.",
                danger: false
            )
        } else {
            line("Repository") {
                Button { path.append("github") } label: {
                    HStack(spacing: 4) {
                        Text(model.githubRepo.isEmpty ? "Choose" : model.githubRepo).opFont(.monoSmall).foregroundStyle(c.foreground)
                            .lineLimit(1).truncationMode(.middle)
                        OPIcon.chevronRight.view(size: 11).foregroundStyle(c.faintForeground)
                    }
                    .contentShape(Rectangle().inset(by: -8))
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Repository")
                .accessibilityValue(model.githubRepo.isEmpty ? "None" : model.githubRepo)
            }
            if !model.githubRepo.isEmpty {
                hairline
                line("Start from", hint: model.githubBranchError, hintDanger: true) {
                    if model.githubBranches != nil {
                        Button { path.append("branches") } label: {
                            HStack(spacing: 4) {
                                Text(model.githubBase.isEmpty ? "—" : model.githubBase).opFont(.monoSmall).foregroundStyle(c.foreground)
                                    .lineLimit(1).truncationMode(.middle)
                                OPIcon.chevronRight.view(size: 11).foregroundStyle(c.faintForeground)
                            }
                            .contentShape(Rectangle().inset(by: -8))
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Start from")
                        .accessibilityValue(model.githubBase)
                    } else if model.githubBranchError == nil {
                        ProgressView().controlSize(.mini)
                    }
                }
                hairline
                line("New branch", hint: model.branchValid ? "Starts in \(model.githubWorktreePath)" : "That is not a branch name git would take.",
                     hintDanger: !model.branchValid) {
                    TextField("", text: $model.branch)
                        .opFont(.monoSmall).foregroundStyle(c.foreground)
                        .multilineTextAlignment(.trailing)
                        .textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.asciiCapable)
                        .submitLabel(.go).onSubmit(create)
                        .accessibilityLabel("New branch")
                }
            }
        }
    }

    private var folderRow: some View {
        line("Folder") {
            Button { path.append("folder") } label: {
                HStack(spacing: 4) {
                    Text(folderText).opFont(.monoSmall).foregroundStyle(c.foreground)
                        .lineLimit(1).truncationMode(.head)
                    OPIcon.chevronRight.view(size: 11).foregroundStyle(c.faintForeground)
                }
                .contentShape(Rectangle().inset(by: -8))
            }
            .buttonStyle(.plain)
            .disabled(!model.connected)
            .opacity(model.connected ? 1 : 0.5)
            .accessibilityLabel("Folder")
            .accessibilityValue(folderText)
        }
    }

    private var folderText: String {
        if model.hostId == nil { return "—" }
        if !model.connected { return "Connecting…" }
        return model.folder.isEmpty ? "Choose" : model.tilde(model.folder)
    }

    @ViewBuilder private var worktreeRows: some View {
        line("New worktree", hint: model.worktree ? "Starts in \(model.worktreePath)" : model.currentBranch.map { "On \($0)" }) {
            Toggle("", isOn: $model.worktree.animation(.easeInOut(duration: 0.15)))
                .labelsHidden().tint(c.accent).scaleEffect(0.8, anchor: .trailing)
                .accessibilityLabel("Work in a new worktree")
        }
        if model.worktree {
            hairline
            line("New branch", hint: model.branchValid ? nil : "That is not a branch name git would take.", hintDanger: true) {
                TextField("", text: $model.branch)
                    .opFont(.monoSmall).foregroundStyle(c.foreground)
                    .multilineTextAlignment(.trailing)
                    .textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.asciiCapable)
                    .submitLabel(.go).onSubmit(create)
                    .accessibilityLabel("New branch")
            }
            hairline
            line("Start from", hint: model.source.hasPrefix("published ") ? "Fetches the latest on Create" : "Uses this machine's commit") {
                Button { path.append("local-branches") } label: {
                    HStack(spacing: 4) {
                        Text(model.sources.first { $0.value == model.source }?.label ?? "—").opFont(.monoSmall)
                            .foregroundStyle(c.foreground).lineLimit(1).truncationMode(.middle)
                        OPIcon.chevronRight.view(size: 11).foregroundStyle(c.faintForeground)
                    }
                    .contentShape(Rectangle().inset(by: -8))
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Start from")
                .accessibilityValue(model.sources.first { $0.value == model.source }?.label ?? "")
            }
        }
    }

    @ViewBuilder private var modelRow: some View {
        line("Model") {
            if model.modelsFailed {
                TextField("", text: $model.model, prompt: Text("Default").foregroundStyle(c.faintForeground))
                    .opFont(.monoSmall).multilineTextAlignment(.trailing)
                    .textInputAutocapitalization(.never).autocorrectionDisabled()
                    .submitLabel(.go).onSubmit(create)
                    .accessibilityLabel("Model")
            } else if let models = model.models {
                Menu {
                    Picker("Model", selection: $model.model) {
                        if !model.automaticGemini { Text("Default").tag("") }
                        ForEach(models, id: \.id) { Text($0.label).tag($0.id) }
                    }
                    .pickerStyle(.inline)
                } label: {
                    menuValue(models.first { $0.id == model.model }?.label ?? "Default")
                }
                .accessibilityLabel("Model")
            } else if model.usable {
                ProgressView().controlSize(.mini)
            } else {
                menuValue("Default").opacity(0.5)
            }
        }
    }

    private var nameRow: some View {
        line("Name") {
            TextField("", text: $model.name, prompt: Text("Optional").foregroundStyle(c.faintForeground))
                .opFont(.footnote).foregroundStyle(c.foreground)
                .multilineTextAlignment(.trailing)
                .submitLabel(.go).onSubmit(create)
                .accessibilityLabel("Name")
        }
    }

    // MARK: Prompt

    private var promptBlock: some View {
        VStack(alignment: .leading, spacing: 6) {
            if !model.attachments.isEmpty {
                ScrollView(.horizontal) {
                    HStack(spacing: 8) {
                        ForEach(model.attachments) { attachment in thumbnail(attachment) }
                    }
                    .padding(.top, 6).padding(.trailing, 6)
                }
                .scrollIndicators(.hidden)
                .accessibilityLabel("Attached images")
            }
            VStack(spacing: 4) {
                PromptField(text: $model.prompt, focused: $promptFocused, placeholder: "First prompt", font: .footnote,
                            lines: nil, submit: .onCommandReturn { if model.canCreate { create() } },
                            onImages: model.canAttach ? { images in
                                for (data, type) in images { Task { await model.attach(data, type: type) } }
                            } : nil)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                    .frame(minHeight: model.promptFirst ? 240 : 140)
                HStack(spacing: 4) {
                    Menu {
                        ForEach(ImageSource.available) { s in
                            Button { source = s } label: { Label(s.label, systemImage: s.symbol) }
                        }
                    } label: {
                        OPIcon.plus.view(size: 14).foregroundStyle(c.mutedForeground)
                            .frame(width: 28, height: 28)
                            .contentShape(Rectangle().inset(by: -8))
                    }
                    .disabled(!model.canAttach)
                    .opacity(model.canAttach ? 1 : 0.5)
                    .accessibilityLabel("Add an attachment")
                    Spacer(minLength: 0)
                    if promptFocused {
                        Button { promptFocused = false } label: {
                            Image(systemName: "keyboard.chevron.compact.down").font(.system(size: 13))
                                .foregroundStyle(c.mutedForeground)
                                .frame(width: 28, height: 28)
                                .contentShape(Rectangle().inset(by: -8))
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Hide keyboard")
                    }
                    DictationButton(text: $model.prompt, dictation: dictation)
                        .disabled(model.busy)
                }
                .padding(.horizontal, -4)
            }
            .padding(.horizontal, 10).padding(.vertical, 8)
            .frame(minHeight: model.promptFirst ? 300 : 200, alignment: .top)
            .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.md))
            .opBorder(promptFocused ? c.accent : c.border, radius: OPRadius.md)
            .padding(.bottom, 8)
            .id("prompt")
            .contentShape(Rectangle())
            .onTapGesture { promptFocused = true }
            if model.imageFailed {
                Text("An image could not be sent to the machine. Remove it to start.").opFont(.caption).foregroundStyle(c.danger)
            }
        }
    }

    private func thumbnail(_ attachment: NewSessionModel.Attachment) -> some View {
        let failed = attachment.error != nil
        let uploading = attachment.path == nil && !failed
        return Group {
            if let preview = attachment.preview {
                Image(uiImage: preview).resizable().scaledToFill()
            } else {
                c.elevated
            }
        }
        .frame(width: 48, height: 48)
        .clipShape(RoundedRectangle(cornerRadius: OPRadius.sm))
        .opBorder(failed ? c.danger : c.border, radius: OPRadius.sm)
        .opacity(failed ? 0.4 : uploading ? 0.5 : 1)
        .overlay { if uploading { ProgressView().controlSize(.mini) } }
        .failureReason(attachment.error)
        .overlay(alignment: .topTrailing) {
            Button { model.remove(attachment.id) } label: {
                Image(systemName: "xmark").font(.system(size: 8, weight: .bold)).foregroundStyle(c.mutedForeground)
                    .frame(width: 16, height: 16)
                    .background(c.card, in: Circle())
                    .overlay(Circle().strokeBorder(c.border, lineWidth: 1))
                    .contentShape(Rectangle().inset(by: -12))
            }
            .buttonStyle(.plain)
            .offset(x: 5, y: -5)
            .disabled(model.busy)
            .accessibilityLabel("Remove image")
        }
    }

    private func callout(_ text: String, danger: Bool) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: danger ? "exclamationmark.triangle" : "info.circle").font(.system(size: 12))
            Text(text).opFont(.footnote).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .foregroundStyle(danger ? c.danger : c.mutedForeground)
        .padding(.vertical, 8)
    }
}

extension PermissionMode {
    var id: String {
        switch self {
        case .fullAccess: "full-access"
        case .auto: "auto"
        case .acceptEdits: "accept-edits"
        case .ask: "ask"
        case .plan: "plan"
        }
    }
}

