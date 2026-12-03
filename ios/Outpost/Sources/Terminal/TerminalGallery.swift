#if DEBUG
import OutpostModel
import SwiftUI

/// The terminal's chrome in states that are hard to reach live: every banner, the ended state, the key bar's modifiers.
struct TerminalGallery: View {
    @Environment(\.op) private var c

    private let states: [TerminalClient.State] = [.opening, .reconnecting, .notConnected, .takenOver]

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                section("Banner") {
                    VStack(spacing: 0) {
                        ForEach(Array(states.enumerated()), id: \.offset) { _, state in
                            TerminalBanner(state: state) {}
                        }
                    }
                    .background(Color(uiColor: TerminalPalette.background))
                }
                section("Ended") {
                    TerminalEnded {}.frame(height: 140)
                }
                section("Key bar") {
                    VStack(spacing: 0) {
                        TerminalKeyBar(ctrl: .off, alt: .off, press: { _ in }, toggle: { _ in }, paste: {}, hide: {})
                        TerminalKeyBar(ctrl: .armed, alt: .off, press: { _ in }, toggle: { _ in }, paste: {}, hide: {})
                        TerminalKeyBar(ctrl: .locked, alt: .armed, press: { _ in }, toggle: { _ in }, paste: {}, hide: {})
                    }
                }
            }
            .padding(16)
        }
        .background(c.background)
        .navigationTitle("Terminal gallery")
    }

    private func section<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title).opFont(.overline).foregroundStyle(c.faintForeground)
            content().clipShape(RoundedRectangle(cornerRadius: OPRadius.md))
        }
    }
}

#Preview("Terminal gallery") {
    NavigationStack { TerminalGallery() }
}
#endif
