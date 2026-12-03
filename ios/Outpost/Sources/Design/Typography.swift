import SwiftUI
import UIKit

/// The named type ramp. Every step scales with Dynamic Type relative to a system text style.
enum OPFont: CaseIterable {
    case display, title1, title2, title3, headline
    case body, bodyMedium, bodyStrong, prose
    case callout, calloutMedium
    case footnote, footnoteMedium, footnoteStrong
    case caption, caption2, badge, micro, overline, eyebrow
    case mono, monoSmall, monoCode, monoMicro, monoTiny

    /// PostScript names as read from the bundled files: the static Plex TTFs abbreviate weights.
    enum Face {
        static let sans = "IBMPlexSans"
        static let sansMedium = "IBMPlexSans-Medm"
        static let sansSemiBold = "IBMPlexSans-SmBld"
        static let mono = "IBMPlexMono"
        static let monoMedium = "IBMPlexMono-Medm"
    }

    struct Spec {
        let face: String
        let size: CGFloat
        let style: UIFont.TextStyle
        let lineHeight: CGFloat
        let trackingEm: CGFloat
        /// Mono SemiBold isn't bundled yet; it is synthesised from Medium, as the web synthesises it.
        var bold = false
        var uppercase = false
        var scales = true
    }

    var spec: Spec {
        switch self {
        case .display: Spec(face: Face.sansSemiBold, size: 30, style: .largeTitle, lineHeight: 36, trackingEm: 0)
        case .title1: Spec(face: Face.sansSemiBold, size: 24, style: .title1, lineHeight: 32, trackingEm: -0.025)
        case .title2: Spec(face: Face.sansSemiBold, size: 20, style: .title2, lineHeight: 28, trackingEm: 0)
        case .title3: Spec(face: Face.sansSemiBold, size: 18, style: .title3, lineHeight: 28, trackingEm: -0.025)
        case .headline: Spec(face: Face.sansSemiBold, size: 16, style: .headline, lineHeight: 24, trackingEm: 0)
        case .body: Spec(face: Face.sans, size: 14, style: .body, lineHeight: 20, trackingEm: 0)
        case .bodyMedium: Spec(face: Face.sansMedium, size: 14, style: .body, lineHeight: 20, trackingEm: 0)
        case .bodyStrong: Spec(face: Face.sansSemiBold, size: 14, style: .body, lineHeight: 20, trackingEm: 0)
        case .prose: Spec(face: Face.sans, size: 13, style: .body, lineHeight: 20.15, trackingEm: 0)
        case .callout: Spec(face: Face.sans, size: 13, style: .callout, lineHeight: 18.85, trackingEm: 0)
        case .calloutMedium: Spec(face: Face.sansMedium, size: 13, style: .callout, lineHeight: 18.85, trackingEm: 0)
        case .footnote: Spec(face: Face.sans, size: 12, style: .footnote, lineHeight: 16, trackingEm: 0)
        case .footnoteMedium: Spec(face: Face.sansMedium, size: 12, style: .footnote, lineHeight: 16, trackingEm: 0)
        case .footnoteStrong: Spec(face: Face.sansSemiBold, size: 12, style: .footnote, lineHeight: 16, trackingEm: 0)
        case .caption: Spec(face: Face.sans, size: 11.5, style: .caption1, lineHeight: 16, trackingEm: 0)
        case .caption2: Spec(face: Face.sans, size: 11, style: .caption2, lineHeight: 16, trackingEm: 0)
        case .badge: Spec(face: Face.sansMedium, size: 11, style: .caption2, lineHeight: 20, trackingEm: 0)
        case .micro: Spec(face: Face.sansSemiBold, size: 10.5, style: .caption2, lineHeight: 15.2, trackingEm: 0)
        case .overline: Spec(face: Face.sansSemiBold, size: 10, style: .caption2, lineHeight: 14.5, trackingEm: 0.16, uppercase: true)
        case .eyebrow: Spec(face: Face.sansSemiBold, size: 11, style: .caption2, lineHeight: 15.95, trackingEm: 0.2, uppercase: true)
        case .mono: Spec(face: Face.mono, size: 12, style: .footnote, lineHeight: 16, trackingEm: 0)
        case .monoSmall: Spec(face: Face.mono, size: 11, style: .caption2, lineHeight: 15.95, trackingEm: 0)
        case .monoCode: Spec(face: Face.mono, size: 11.5, style: .caption1, lineHeight: 17.25, trackingEm: 0)
        case .monoMicro: Spec(face: Face.mono, size: 10.5, style: .caption2, lineHeight: 15.2, trackingEm: 0)
        case .monoTiny: Spec(face: Face.monoMedium, size: 9, style: .caption2, lineHeight: 9, trackingEm: 0, bold: true, scales: false)
        }
    }

    /// The scaled UIFont for the current content size.
    func uiFont(for traits: UITraitCollection? = nil) -> UIFont {
        let s = spec
        let size = s.scales ? UIFontMetrics(forTextStyle: s.style).scaledValue(for: s.size, compatibleWith: traits) : s.size
        return UIFont(name: s.face, size: size) ?? .systemFont(ofSize: size)
    }
}

private struct OPText: ViewModifier {
    let style: OPFont
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    func body(content: Content) -> some View {
        let s = style.spec
        // From the environment, not the screen, so the app's own text size setting applies.
        let font = style.uiFont(for: UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(dynamicTypeSize)))
        let lineHeight = s.lineHeight * font.pointSize / s.size
        let gap = max(0, lineHeight - font.lineHeight)
        content
            .font(Font(font))
            .fontWeight(s.bold ? .semibold : nil)
            .tracking(s.trackingEm * font.pointSize)
            .lineSpacing(gap)
            .padding(.vertical, gap / 2)
            .textCase(s.uppercase ? .uppercase : nil)
    }
}

extension View {
    func opFont(_ style: OPFont) -> some View {
        modifier(OPText(style: style))
    }
}
