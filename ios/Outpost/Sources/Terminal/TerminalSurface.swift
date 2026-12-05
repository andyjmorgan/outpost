import OutpostModel
import SwiftUI
import UIKit

/// A shell's emulator on screen. The emulator view belongs to the session and moves between surfaces.
struct TerminalSurface: UIViewRepresentable {
    let session: TerminalSession
    var focused = true
    @Environment(\.colorScheme) private var scheme

    func makeUIView(context: Context) -> Holder {
        let holder = Holder()
        holder.backgroundColor = TerminalPalette.background
        return holder
    }

    func updateUIView(_ holder: Holder, context: Context) {
        holder.adopt(session)
        session.applyScheme(light: scheme == .light)
        if focused, holder.focusedId != session.id {
            holder.focusedId = session.id
            DispatchQueue.main.async { _ = session.view.becomeFirstResponder() }
        }
    }

    /// Insets the emulator 8 pt at the sides and 6 at the top, and tells the session when the grid settles.
    final class Holder: UIView {
        private weak var session: TerminalSession?
        var focusedId: String?

        func adopt(_ session: TerminalSession) {
            self.session = session
            if session.view.superview !== self {
                addSubview(session.view)
                setNeedsLayout()
            }
        }

        override func layoutSubviews() {
            super.layoutSubviews()
            guard let session, session.view.superview === self else { return }
            let frame = bounds.inset(by: UIEdgeInsets(top: 6, left: 8, bottom: 0, right: 8))
            if session.view.frame != frame { session.view.frame = frame }
            DispatchQueue.main.async { [weak session] in session?.sized() }
        }

        override func didMoveToWindow() {
            super.didMoveToWindow()
            if window != nil { setNeedsLayout() }
        }
    }
}

/// The strip above the terminal while the shell isn't live.
struct TerminalBanner: View {
    let state: TerminalClient.State
    let retry: () -> Void
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        Group {
            if let note = state.note {
                HStack(spacing: 8) {
                    Text(note).font(.custom("IBMPlexMono", fixedSize: 11)).foregroundStyle(TerminalPalette.note)
                    if state.offersRetry {
                        Button(action: retry) {
                            Text("Retry").font(.custom("IBMPlexMono", fixedSize: 11)).foregroundStyle(Color(hex: 0xCAD5E2))
                                .padding(.horizontal, 6).padding(.vertical, 1)
                                .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(Color(hex: 0x45556C), lineWidth: 1))
                                .frame(minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                    }
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 12)
                .frame(height: 28)
                .background(TerminalPalette.chrome)
                .overlay(alignment: .bottom) { Rectangle().fill(TerminalPalette.hairline).frame(height: 1) }
                .transition(.opacity)
                .onAppear { UIAccessibility.post(notification: .announcement, argument: note) }
            }
        }
        .animation(reduceMotion ? nil : .easeOut(duration: 0.15), value: state.note)
    }
}

/// What a shell that has stopped leaves behind.
struct TerminalEnded: View {
    let again: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        VStack(spacing: 12) {
            Text("The shell has ended.").opFont(.footnote).foregroundStyle(c.mutedForeground)
            Button("Start another", action: again).opStyle(.outline, size: .small)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(c.background)
    }
}

/// A shell's live area: banner, emulator, or its ended state.
struct TerminalPane: View {
    let session: TerminalSession
    var focused = true
    let again: () -> Void
    @Environment(\.scenePhase) private var scenePhase

    var body: some View {
        let state = session.client.state
        VStack(spacing: 0) {
            if case .exited = state {
                TerminalEnded(again: again)
            } else if state == .closed {
                TerminalEnded(again: again)
            } else {
                TerminalBanner(state: state) { session.client.retry() }
                TerminalSurface(session: session, focused: focused)
                    .background(Color(uiColor: TerminalPalette.background))
                if state == .gone {
                    TerminalEnded(again: again).frame(height: 96)
                }
            }
        }
        .onChange(of: scenePhase) { _, phase in if phase == .active { session.client.wake() } }
    }
}
