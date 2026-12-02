import OutpostModel
import OutpostTransport
import PhotosUI
import SwiftUI

/// The bar under the conversation: staged images, the session's status line, then the box with Attach,
/// Settings, the text, Stop and Send. One row while the text fits on a line; past that the text takes
/// the full width and the buttons drop to a row of their own.
struct ComposerBar: View {
    let model: SessionScreenModel
    var focused: FocusState<Bool>.Binding
    @Binding var panel: Bool
    @Binding var choosingPhotos: Bool
    let onSend: () -> Void
    @State private var picking: [PhotosPickerItem] = []
    @Environment(\.op) private var c
    @Environment(\.layoutIsRegular) private var regular

    /// One line until the field is selected; then the text gets the full top row and the buttons a row below.
    private var open: Bool { focused.wrappedValue }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if !model.attachments.isEmpty { strip.padding(.bottom, 6) }
            if model.session != nil { StatusLine(model: model).padding(.horizontal, 2).padding(.bottom, 4) }
            box
        }
        .padding(.horizontal, regular ? 32 : 16)
        .padding(.top, 6)
        // The home-indicator inset already gives the spec's max(8, inset); the 8 is only for the keyboard.
        .padding(.bottom, focused.wrappedValue ? 8 : 0)
        .background(c.background.ignoresSafeArea(edges: .bottom))
        .overlay(alignment: .top) { Rectangle().fill(c.border).frame(height: 1) }
        .photosPicker(isPresented: $choosingPhotos, selection: $picking, maxSelectionCount: 10, matching: .images)
        .sheet(isPresented: $panel) {
            ComposerPanel(model: model) {
                panel = false
                // The picker can't present until the panel has gone.
                Task { try? await Task.sleep(for: .milliseconds(350)); choosingPhotos = true }
            }
        }
        .task(id: model.session?.harness) { await model.loadModels() }
        .onChange(of: picking) { _, items in
            guard !items.isEmpty else { return }
            picking = []
            for item in items {
                Task {
                    guard let data = try? await item.loadTransferable(type: Data.self) else { return }
                    await model.attach(data, type: item.supportedContentTypes.first)
                }
            }
        }
    }

    // MARK: Box

    /// The field keeps one place in the tree whichever way the box is laid out: moving it would make
    /// SwiftUI treat it as a new field, drop focus, close the box and loop.
    private var box: some View {
        VStack(spacing: 2) {
            HStack(spacing: 2) {
                if !open { plusMenu }
                field
                if !open { trailing }
            }
            if open {
                HStack(spacing: 2) {
                    plusMenu
                    Spacer(minLength: 0)
                    trailing
                }
            }
        }
        .padding(4)
        .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.md))
        .opBorder(c.border, radius: OPRadius.md)
        .animation(.easeOut(duration: 0.15), value: open)
    }

    private var field: some View {
        TextField("", text: Bindable(model).draft,
                  prompt: Text(model.placeholder).foregroundStyle(c.faintForeground), axis: .vertical)
            .lineLimit(open ? 1...8 : 1...1)
            .opFont(.prose)
            .foregroundStyle(c.foreground)
            .tint(c.accent)
            .focused(focused)
            .disabled(!model.canSteer || model.session == nil)
            .submitLabel(.return)
            .onKeyPress(.return, phases: .down) { press in
                // A hardware Return sends and Shift-Return is a newline; the soft keyboard's Return is a newline.
                if press.modifiers.contains(.shift) {
                    model.draft += "\n"
                } else {
                    send()
                }
                return .handled
            }
            .onKeyPress(.escape) {
                focused.wrappedValue = false
                return .handled
            }
            .padding(.vertical, 4).padding(.horizontal, 6)
            .frame(minHeight: 28, alignment: .leading)
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityLabel(model.placeholder)
    }

    @ViewBuilder private var trailing: some View {
        if model.showsStop {
            square(.square, tint: c.danger, label: "Stop") {
                UIImpactFeedbackGenerator(style: .rigid).impactOccurred()
                Task { await model.interrupt() }
            }
            .padding(.trailing, 2)
        }
        if !model.showsStop || model.canSend {
            sendButton
        }
    }

    private var sendButton: some View {
        Button { send() } label: {
            Group {
                if model.sending { ProgressView().controlSize(.mini).tint(c.accent) } else {
                    OPIcon.arrowUp.view(size: 14)
                }
            }
            .foregroundStyle(c.accent)
            .frame(width: 28, height: 28)
            .overlay(RoundedRectangle(cornerRadius: OPRadius.md).strokeBorder(c.accent.opacity(0.55), lineWidth: 1))
            .opacity(model.canSend ? 1 : 0.5)
            .contentShape(Rectangle().inset(by: -8))
        }
        .buttonStyle(.plain)
        .disabled(!model.canSend)
        .keyboardShortcut(.return, modifiers: .command)
        .accessibilityLabel("Send")
    }

    private var plusMenu: some View {
        Button { panel = true } label: { ghost(.plus) }
            .buttonStyle(.plain)
            .disabled(model.session == nil || !model.canSteer)
            .opacity(model.session != nil && model.canSteer ? 1 : 0.5)
            .accessibilityLabel("Add an image or change session settings")
    }

    private func ghost(_ icon: OPIcon) -> some View {
        icon.view(size: 14).foregroundStyle(c.mutedForeground)
            .frame(width: 28, height: 28)
            .contentShape(Rectangle())
            .contentShape(Rectangle().inset(by: -8))
    }

    private func square(_ icon: OPIcon, tint: Color, label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            icon.view(size: 12).foregroundStyle(tint)
                .frame(width: 28, height: 28)
                .overlay(RoundedRectangle(cornerRadius: OPRadius.md).strokeBorder(tint.opacity(0.45), lineWidth: 1))
                .contentShape(Rectangle().inset(by: -8))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
    }

    private func send() {
        guard model.canSend else { return }
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
        onSend()
        Task { await model.send() }
    }

    // MARK: Attachments

    private var strip: some View {
        ScrollView(.horizontal) {
            HStack(spacing: 6) {
                ForEach(model.attachments) { a in
                    ZStack {
                        if let preview = a.preview {
                            Image(uiImage: preview).resizable().scaledToFill()
                        } else {
                            c.elevated
                        }
                        if a.uploading { c.background.opacity(0.5); ProgressView().controlSize(.small) }
                        if a.error != nil { c.danger.opacity(0.35); OPIcon.circleAlert.view(size: 16).foregroundStyle(c.onAccent) }
                    }
                    .frame(width: 44, height: 44)
                    .clipShape(RoundedRectangle(cornerRadius: OPRadius.sm))
                    .opBorder(a.error != nil ? c.danger : c.border, radius: OPRadius.sm)
                    .overlay(alignment: .topTrailing) {
                        Button { model.removeAttachment(a.id) } label: {
                            OPIcon.symbol("xmark").view(size: 8).foregroundStyle(c.foreground)
                                .frame(width: 16, height: 16)
                                .background(c.elevated, in: Circle())
                                .overlay(Circle().stroke(c.border, lineWidth: 1))
                                .contentShape(Rectangle().inset(by: -10))
                        }
                        .buttonStyle(.plain)
                        .offset(x: 5, y: -5)
                        .accessibilityLabel("Remove image")
                    }
                    .accessibilityElement(children: .contain)
                    .accessibilityLabel(a.error ?? (a.uploading ? "Image, uploading" : "Image"))
                }
            }
            .padding(.top, 6).padding(.trailing, 6)
        }
        .scrollIndicators(.hidden)
    }
}

/// Agent · model · effort · mode, and the context ring; Full access reads red.
private struct StatusLine: View {
    let model: SessionScreenModel
    @Environment(\.op) private var c
    @State private var lastUsage: (used: Int, window: Int)?

    var body: some View {
        let s = model.session
        let modelName = s?.model.flatMap { id in model.models.first { $0.id == id || $0.resolved == id }?.label ?? id }
        let head = [modelName, s?.effort.map(EffortLabel.of)].compactMap { $0 }.filter { !$0.isEmpty }
        let mode = PermissionMode.of(s)
        HStack(spacing: 6) {
            Image(s?.harness == "codex" ? "HarnessCodex" : "HarnessClaude").resizable().scaledToFit()
                .frame(width: 12, height: 12).opacity(0.6)
            (Text(head.isEmpty ? "" : head.joined(separator: " · ") + " · ")
             + Text(mode.label).foregroundStyle(mode == .fullAccess ? c.danger.opacity(0.8) : c.faintForeground))
                .lineLimit(1)
            Spacer(minLength: 0)
            if let usage = lastUsage {
                Button { model.detailsAsked = true } label: {
                    ContextMeter(used: usage.used, window: usage.window).contentShape(Rectangle().inset(by: -12))
                }
                .buttonStyle(.plain)
                .accessibilityHint("Shows details")
            }
        }
        .opFont(.caption2)
        .foregroundStyle(c.faintForeground)
        .frame(height: 16)
        .accessibilityElement(children: .combine)
        .onChange(of: s?.contextUsage, initial: true) { _, usage in
            if let usage, usage.window > 0 { lastUsage = (usage.used, usage.window) }
        }
    }
}

struct ContextMeter: View {
    let used: Int
    let window: Int
    @Environment(\.op) private var c

    var body: some View {
        let n = min(100, Int((100 * Double(used) / Double(window)).rounded()))
        let tone = n >= 85 ? c.danger : n >= 65 ? c.warning : c.mutedForeground
        HStack(spacing: 4) {
            ZStack {
                Circle().stroke(tone.opacity(0.25), lineWidth: 2)
                Circle().trim(from: 0, to: Double(n) / 100).stroke(tone, style: StrokeStyle(lineWidth: 2))
                    .rotationEffect(.degrees(-90))
            }
            .frame(width: 10, height: 10)
            Text("\(n)%").opFont(.monoTiny).monospacedDigit()
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Context used, \(n) percent")
        .accessibilityValue("\(used.formatted()) of \(window.formatted()) tokens")
    }
}

enum EffortLabel {
    static func of(_ effort: String) -> String {
        ["minimal": "Minimal", "low": "Low", "medium": "Medium", "high": "High", "xhigh": "Extra high", "max": "Max"][effort] ?? effort
    }
}

enum PermissionMode: CaseIterable {
    case fullAccess, auto, acceptEdits, ask, plan

    var label: String {
        switch self {
        case .fullAccess: "Full access"
        case .auto: "Auto"
        case .acceptEdits: "Accept edits"
        case .ask: "Ask"
        case .plan: "Plan"
        }
    }

    /// Short enough for one line in the panel's narrow column (owner's wording, not the spec's).
    var hint: String {
        switch self {
        case .fullAccess: "Tools run without approval"
        case .auto: "Asks only when unsure"
        case .acceptEdits: "Edits run, other tools ask"
        case .ask: "Asks before changing things"
        case .plan: "Plans only, changes nothing"
        }
    }

    var args: [String: JSONValue] {
        switch self {
        case .fullAccess: ["mode": "full-access", "plan": false]
        case .auto: ["mode": "auto", "plan": false]
        case .acceptEdits: ["mode": "accept-edits", "plan": false]
        case .ask: ["mode": "ask", "plan": false]
        case .plan: ["mode": "ask", "plan": true]
        }
    }

    static func of(_ session: Session?) -> PermissionMode {
        guard let session else { return .fullAccess }
        if session.plan { return .plan }
        return ["full-access": .fullAccess, "auto": .auto, "accept-edits": .acceptEdits, "ask": .ask][session.mode] ?? .fullAccess
    }
}

/// The + panel: add an image, then this session's model, reasoning and permissions. Each choice goes at once
/// and holds from the next turn.
struct ComposerPanel: View {
    let model: SessionScreenModel
    let addImage: () -> Void
    @State private var height: CGFloat = 320
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
        HStack(alignment: .center, spacing: 16) {
            Button(action: addImage) {
                VStack(spacing: 6) {
                    Image(systemName: "photo.on.rectangle").font(.system(size: 18))
                    Text("Photos").opFont(.footnote)
                }
                .foregroundStyle(model.canAttach ? c.foreground : c.faintForeground)
                .frame(width: 88, height: 88)
                .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.md))
                .opBorder(c.border, radius: OPRadius.md)
            }
            .buttonStyle(.plain)
            .disabled(!model.canAttach)
            .accessibilityLabel("Add an image")
            .frame(maxWidth: model.session?.agent == nil ? 104 : .infinity)
            if model.session?.agent == nil, let s = model.session {
                SettingsRows(model: model, session: s)
            }
        }
        }
        .padding(.horizontal, 20)
        .padding(.top, 24)
        .padding(.bottom, 12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = $0 }
        .presentationDetents([.height(height)])
        .presentationDragIndicator(.visible)
        .presentationBackground(c.card)
        .task { await model.loadModels() }
    }
}

private struct SettingsRows: View {
    let model: SessionScreenModel
    let session: Session
    @Environment(\.op) private var c

    var body: some View {
        let current = session.model.flatMap { id in model.models.first { $0.id == id || $0.resolved == id } }
        let mode = PermissionMode.of(session)
        VStack(alignment: .leading, spacing: 0) {
            row("Model", value: current?.label ?? session.model ?? "Default") {
                Picker("Model", selection: Binding(get: { current?.id ?? session.model ?? "" }, set: { id in
                    guard !id.isEmpty, id != (current?.id ?? session.model) else { return }
                    Task { await model.configure(["model": .string(id)]) }
                })) {
                    if let raw = session.model, current == nil { Text(raw).tag(raw) }
                    if session.model == nil { Text("Default").tag("") }
                    ForEach(model.models, id: \.id) { Text($0.label).tag($0.id) }
                }
            }
            .disabled(model.models.isEmpty)
            if let efforts = current?.efforts, !efforts.isEmpty {
                row("Reasoning", value: session.effort.map(EffortLabel.of) ?? "Default") {
                    Picker("Reasoning", selection: Binding(get: { session.effort ?? "" }, set: { effort in
                        guard !effort.isEmpty, effort != session.effort else { return }
                        Task { await model.configure(["effort": .string(effort)]) }
                    })) {
                        if session.effort == nil { Text("Default").tag("") } else if let e = session.effort, !efforts.contains(e) {
                            Text(EffortLabel.of(e)).tag(e)
                        }
                        ForEach(efforts, id: \.self) { Text(EffortLabel.of($0)).tag($0) }
                    }
                }
            }
            row("Permissions", value: mode.label, tint: mode == .fullAccess ? c.danger : c.foreground) {
                Picker("Permissions", selection: Binding(get: { mode }, set: { new in
                    guard new != mode else { return }
                    Task { await model.configure(new.args) }
                })) {
                    ForEach(PermissionMode.allCases.filter { $0 != .plan || session.harness != "codex" }, id: \.self) {
                        Text($0.label).tag($0)
                    }
                }
            }
            Text(mode.hint).opFont(.caption).foregroundStyle(c.faintForeground).lineLimit(1)
                .padding(.top, -6)
        }
    }

    /// The value is drawn in the app's type rather than the system menu's, so it fits a narrow column.
    private func row<P: View>(_ label: String, value: String, tint: Color? = nil,
                              @ViewBuilder picker: () -> P) -> some View {
        Menu {
            picker().pickerStyle(.inline)
        } label: {
            HStack(spacing: 10) {
                Text(label).opFont(.footnote).foregroundStyle(c.foreground).lineLimit(1)
                Spacer(minLength: 8)
                HStack(spacing: 4) {
                    Text(value).opFont(.footnoteMedium).lineLimit(1)
                    Image(systemName: "chevron.up.chevron.down").font(.system(size: 9))
                }
                .foregroundStyle(tint ?? c.foreground)
                .fixedSize()
            }
            .frame(minHeight: 36)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
        .accessibilityValue(value)
    }
}
