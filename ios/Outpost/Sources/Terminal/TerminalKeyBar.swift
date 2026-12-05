import OutpostModel
import SwiftUI
import UIKit

/// The keys a phone keyboard lacks, riding above it: Esc, Tab, sticky Ctrl and Alt, arrows and the shell's punctuation.
struct TerminalKeyBar: View {
    var ctrl: StickyModifier.State
    var alt: StickyModifier.State
    let press: (TerminalKey) -> Void
    let toggle: (TerminalModifiers) -> Void
    let paste: () -> Void
    let hide: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 0) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    KeyCap(label: "esc", name: "Escape") { press(.escape) }
                    KeyCap(label: "tab", name: "Tab") { press(.tab) }
                    ModifierCap(label: "ctrl", name: "Control", state: ctrl, accent: c.accent) { toggle(.control) }
                    ModifierCap(label: "alt", name: "Alt", state: alt, accent: c.accent) { toggle(.alt) }
                    ForEach(TerminalKey.bar, id: \.self) { key in
                        KeyCap(label: key.cap, name: key.label, repeats: key.repeats) { press(key) }
                    }
                }
                .padding(.horizontal, 8)
            }
            HStack(spacing: 0) {
                icon("doc.on.clipboard", "Paste", action: paste)
                icon("keyboard.chevron.compact.down", "Hide keyboard", action: hide)
            }
            .padding(.trailing, 4)
        }
        .frame(height: 44)
        .background(TerminalPalette.chrome)
        .overlay(alignment: .top) { Rectangle().fill(TerminalPalette.hairline).frame(height: 1) }
    }

    private func icon(_ symbol: String, _ label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol).font(.system(size: 14)).foregroundStyle(TerminalPalette.chromeMuted)
                .frame(width: 40, height: 44)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
    }
}

private struct KeyCap: View {
    let label: String
    let name: String
    var repeats = false
    let action: () -> Void
    @State private var held: Task<Void, Never>?

    var body: some View {
        Text(label)
            .font(.custom("IBMPlexMono", fixedSize: 13))
            .foregroundStyle(TerminalPalette.chromeText)
            .frame(minWidth: 40, minHeight: 32)
            .padding(.horizontal, label.count > 1 ? 4 : 0)
            .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(TerminalPalette.hairline, lineWidth: 1))
            .frame(height: 44)
            .contentShape(Rectangle())
            .gesture(
                DragGesture(minimumDistance: 0)
                    .onChanged { _ in
                        guard held == nil else { return }
                        UIImpactFeedbackGenerator(style: .light).impactOccurred()
                        UIDevice.current.playInputClick()
                        action()
                        guard repeats else { held = Task {}; return }
                        held = Task { @MainActor in
                            try? await Task.sleep(for: .milliseconds(400))
                            while !Task.isCancelled {
                                action()
                                try? await Task.sleep(for: .milliseconds(80))
                            }
                        }
                    }
                    .onEnded { _ in
                        held?.cancel()
                        held = nil
                    }
            )
            .accessibilityElement()
            .accessibilityLabel(name)
            .accessibilityAddTraits(.isButton)
            .accessibilityAction { action() }
    }
}

private struct ModifierCap: View {
    let label: String
    let name: String
    let state: StickyModifier.State
    let accent: Color
    let toggle: () -> Void

    var body: some View {
        Button(action: toggle) {
            Text(label)
                .font(.custom("IBMPlexMono", fixedSize: 13))
                .foregroundStyle(state == .off ? TerminalPalette.chromeText : accent)
                .frame(minWidth: 40, minHeight: 32)
                .padding(.horizontal, 4)
                .background(state == .locked ? accent.opacity(0.25) : .clear, in: RoundedRectangle(cornerRadius: 6))
                .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(state == .off ? TerminalPalette.hairline : accent, lineWidth: 1))
                .frame(height: 44)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(name)
        .accessibilityValue(state == .off ? "" : state == .locked ? "Locked" : "On")
    }
}

/// Hosts the SwiftUI bar as the terminal's input accessory.
final class KeyBarHost: UIInputView, UIInputViewAudioFeedback {
    private let host: UIHostingController<KeyBarContent>

    init(session: TerminalSession) {
        host = UIHostingController(rootView: KeyBarContent(session: session))
        super.init(frame: CGRect(x: 0, y: 0, width: 320, height: 44), inputViewStyle: .keyboard)
        allowsSelfSizing = true
        host.view.backgroundColor = .clear
        host.view.translatesAutoresizingMaskIntoConstraints = false
        addSubview(host.view)
        NSLayoutConstraint.activate([
            host.view.leadingAnchor.constraint(equalTo: leadingAnchor),
            host.view.trailingAnchor.constraint(equalTo: trailingAnchor),
            host.view.topAnchor.constraint(equalTo: topAnchor),
            host.view.bottomAnchor.constraint(equalTo: bottomAnchor),
            host.view.heightAnchor.constraint(equalToConstant: 44),
        ])
    }

    required init?(coder: NSCoder) { fatalError("not used") }

    var enableInputClicksWhenVisible: Bool { true }
}

/// Holds the session weakly: the session's view owns this bar.
struct KeyBarContent: View {
    weak var session: TerminalSession?

    var body: some View {
        TerminalKeyBar(ctrl: session?.ctrl.state ?? .off, alt: session?.alt.state ?? .off,
                       press: { session?.press($0) }, toggle: { session?.toggle($0) },
                       paste: { session?.paste() }, hide: { session?.hideKeyboard() })
            .environment(\.op, .outpostDark)
    }
}
