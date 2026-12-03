import SwiftUI

enum OPSpace {
    static let hair: CGFloat = 1
    static let xxs: CGFloat = 2
    static let xs: CGFloat = 4
    static let sm: CGFloat = 6
    static let md: CGFloat = 8
    static let lg: CGFloat = 10
    static let xl: CGFloat = 12
    static let gutter: CGFloat = 16
    static let row: CGFloat = 20
    static let page: CGFloat = 24
    static let pageWide: CGFloat = 32
    static let block: CGFloat = 56
}

enum OPSize {
    static let dot: CGFloat = 6
    static let iconSmall: CGFloat = 12
    static let iconButton: CGFloat = 14
    static let icon: CGFloat = 16
    static let iconLarge: CGFloat = 20
    static let controlSmall: CGFloat = 28
    static let control: CGFloat = 32
    static let controlLarge: CGFloat = 36
    static let bar: CGFloat = 44
    static let hitTarget: CGFloat = 44
    static let sidebar: CGFloat = 256
    static let sidebarCollapsed: CGFloat = 64
    static let readable: CGFloat = 768
    static let form: CGFloat = 672
    static let panel: CGFloat = 576
    static let dialog: CGFloat = 512
    static let dialogNarrow: CGFloat = 448
    static let menuMin: CGFloat = 224
}

/// Squared corners are deliberate: don't enlarge to iOS-typical radii.
enum OPRadius {
    static let xs: CGFloat = 3
    static let sm: CGFloat = 4
    static let md: CGFloat = 6
    static let lg: CGFloat = 8
    static let xl: CGFloat = 10
}

enum OPShadow {
    case sm, lg, xl, xxl

    var params: (opacity: Double, radius: CGFloat, y: CGFloat) {
        switch self {
        case .sm: (0.10, 1.5, 1)
        case .lg: (0.10, 7.5, 10)
        case .xl: (0.10, 12.5, 20)
        case .xxl: (0.25, 25, 25)
        }
    }
}

extension View {
    func opShadow(_ shadow: OPShadow) -> some View {
        let p = shadow.params
        return self.shadow(color: .black.opacity(p.opacity), radius: p.radius, x: 0, y: p.y)
    }

    /// A 1 pt border drawn inside the bounds, like a CSS border.
    func opBorder(_ color: Color, radius: CGFloat, width: CGFloat = 1) -> some View {
        overlay(RoundedRectangle(cornerRadius: radius, style: .circular).strokeBorder(color, lineWidth: width))
    }

    /// Keeps the drawn size and makes the tappable area at least 44 × 44 pt.
    func opHitTarget() -> some View {
        frame(minWidth: OPSize.hitTarget, minHeight: OPSize.hitTarget).contentShape(Rectangle())
    }
}

enum OPMotion {
    static let fast = Animation.timingCurve(0.4, 0, 0.2, 1, duration: 0.15)
    static let menuIn = Animation.timingCurve(0, 0, 0.58, 1, duration: 0.14)
    static let overlay = Animation.timingCurve(0, 0, 0.58, 1, duration: 0.16)
    static let dialogIn = Animation.timingCurve(0, 0, 0.58, 1, duration: 0.18)
    static let sheetIn = Animation.timingCurve(0, 0, 0.58, 1, duration: 0.18)
    static let panelIn = Animation.timingCurve(0, 0, 0.58, 1, duration: 0.20)
    static let sidebar = Animation.timingCurve(0.4, 0, 0.2, 1, duration: 0.20)
    static let pinnedIn = Animation.timingCurve(0.2, 0.8, 0.2, 1, duration: 0.22)
    static let pinnedOut = Animation.timingCurve(0.42, 0, 1, 1, duration: 0.18)
    static let meter = Animation.timingCurve(0.4, 0, 0.2, 1, duration: 0.30)
    static let strike = Animation.timingCurve(0, 0, 0.2, 1, duration: 0.38)
    static let spin = Animation.linear(duration: 1).repeatForever(autoreverses: false)
    static let pulse = Animation.timingCurve(0.4, 0, 0.6, 1, duration: 1).repeatForever(autoreverses: true)
}

/// Opacity 1 ↔ 0.5 on a 2 s cycle; static at full opacity under Reduce Motion.
struct Pulsing: ViewModifier {
    let active: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var dim = false

    func body(content: Content) -> some View {
        content
            .opacity(active && !reduceMotion && dim ? 0.5 : 1)
            .onAppear { if active && !reduceMotion { withAnimation(OPMotion.pulse) { dim = true } } }
            .onChange(of: active) { _, on in
                dim = false
                if on && !reduceMotion { withAnimation(OPMotion.pulse) { dim = true } }
            }
    }
}

extension View {
    func pulsing(_ active: Bool = true) -> some View { modifier(Pulsing(active: active)) }
}
