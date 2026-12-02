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
    let onSend: () -> Void
    @State private var picking: [PhotosPickerItem] = []
    @State private var settings = false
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
        .sheet(isPresented: $settings) { SessionSettingsSheet(model: model) }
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
                if !open {
                    attach
                    gear
                }
                field
                if !open { trailing }
            }
            if open {
                HStack(spacing: 2) {
                    attach
                    gear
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
            .keyboardShortcut(".", modifiers: .command)
            .padding(.trailing, 2)
        }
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

    private var attach: some View {
        PhotosPicker(selection: $picking, maxSelectionCount: 10, matching: .images) {
            Image(systemName: "plus").font(.system(size: 14, weight: .regular)).foregroundStyle(c.mutedForeground)
                .frame(width: 28, height: 28)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!model.canAttach)
        .opacity(model.canAttach ? 1 : 0.5)
        .accessibilityLabel("Attach an image")
    }

    @ViewBuilder private var gear: some View {
        if model.session?.agent == nil {
            Button { settings = true } label: { ghost(.symbol("gearshape")) }
                .buttonStyle(.plain)
                .disabled(!model.canSteer || model.session == nil)
                .opacity(model.canSteer && model.session != nil ? 1 : 0.5)
                .accessibilityLabel("Session settings")
                .accessibilityHint("Model, reasoning and permissions")
                .keyboardShortcut(",", modifiers: .command)
        }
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
            if let usage = s?.contextUsage, usage.window > 0 {
                ContextMeter(used: usage.used, window: usage.window)
            }
        }
        .opFont(.caption2)
        .foregroundStyle(c.faintForeground)
        .frame(height: 16)
        .accessibilityElement(children: .combine)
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

    var hint: String {
        switch self {
        case .fullAccess: "Never asks. Every tool call runs without approval."
        case .auto: "Decides for itself what is safe to run, and asks about the rest."
        case .acceptEdits: "File edits go through on their own. Other tools still ask."
        case .ask: "Asks before the first use of each tool that can change things."
        case .plan: "Reads and plans. Changes nothing until you say so."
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

/// Model, reasoning and permissions for this session; each change goes at once and holds from the next turn.
struct SessionSettingsSheet: View {
    let model: SessionScreenModel
    @Environment(\.op) private var c

    var body: some View {
        let s = model.session
        let current = s?.model.flatMap { id in model.models.first { $0.id == id || $0.resolved == id } }
        NavigationStack {
            Form {
                Picker("Model", selection: Binding(get: { current?.id ?? s?.model ?? "" }, set: { id in
                    guard !id.isEmpty, id != (current?.id ?? s?.model) else { return }
                    Task { await model.configure(["model": .string(id)]) }
                })) {
                    if let raw = s?.model, current == nil { Text(raw).tag(raw) }
                    if s?.model == nil { Text("Default").tag("") }
                    ForEach(model.models, id: \.id) { Text($0.label).tag($0.id) }
                }
                .disabled(model.models.isEmpty)
                if let efforts = current?.efforts, !efforts.isEmpty {
                    Picker("Reasoning", selection: Binding(get: { s?.effort ?? "" }, set: { effort in
                        guard !effort.isEmpty, effort != s?.effort else { return }
                        Task { await model.configure(["effort": .string(effort)]) }
                    })) {
                        if s?.effort == nil { Text("Default").tag("") } else if let e = s?.effort, !efforts.contains(e) {
                            Text(EffortLabel.of(e)).tag(e)
                        }
                        ForEach(efforts, id: \.self) { Text(EffortLabel.of($0)).tag($0) }
                    }
                }
                Section {
                    Picker("Permissions", selection: Binding(get: { PermissionMode.of(s) }, set: { mode in
                        guard mode != PermissionMode.of(s) else { return }
                        Task { await model.configure(mode.args) }
                    })) {
                        ForEach(PermissionMode.allCases.filter { $0 != .plan || s?.harness != "codex" }, id: \.self) { mode in
                            Text(mode.label).tag(mode)
                        }
                    }
                    .tint(PermissionMode.of(s) == .fullAccess ? c.danger : c.foreground)
                } footer: {
                    Text(PermissionMode.of(s).hint)
                }
            }
            .pickerStyle(.menu)
            .navigationTitle("This session")
            .navigationBarTitleDisplayMode(.inline)
        }
        .presentationDetents([.height(300), .medium])
        .presentationDragIndicator(.visible)
        .task { await model.loadModels() }
    }
}
