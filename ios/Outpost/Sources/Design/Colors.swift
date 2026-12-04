import SwiftUI

/// The account's palette. Light or dark is the device's; the palette is the account's.
enum OutpostPalette: String, Codable, CaseIterable, Sendable {
    case outpost, boring
}

/// Every colour token, resolved for one palette and scheme. Values from web/src/index.css, resolved in WebKit.
struct OutpostColors: Equatable, Sendable {
    var background: Color
    var foreground: Color
    var card: Color
    var elevated: Color
    var sidebar: Color
    var code: Color
    var codeForeground: Color
    var border: Color
    var borderStrong: Color
    var mutedForeground: Color
    var faintForeground: Color
    var accent: Color
    var accentStrong: Color
    var accentSubtle: Color
    var onAccent: Color
    var success: Color
    var warning: Color
    var danger: Color
    var info: Color
    var plum: Color
    var successStrong: Color
    var warningStrong: Color
    var dangerStrong: Color
    var infoStrong: Color

    static let outpostLight = OutpostColors(
        background: Color(hex: 0xF5F7F4), foreground: Color(hex: 0x172033), card: Color(hex: 0xFFFFFF),
        elevated: Color(hex: 0xEEF2EE), sidebar: Color(hex: 0xEEF2EE), code: Color(hex: 0xEDF0ED),
        codeForeground: Color(hex: 0x26352D), border: Color(hex: 0xDCE2DD), borderStrong: Color(hex: 0xC3CCC5),
        mutedForeground: Color(hex: 0x56635D), faintForeground: Color(hex: 0x7B867F), accent: Color(hex: 0x4F735D),
        accentStrong: Color(hex: 0x42634F), accentSubtle: Color(hex: 0xE5ECE7), onAccent: Color(hex: 0xFFFFFF),
        success: Color(hex: 0x39755C), warning: Color(hex: 0x9A6B2F), danger: Color(hex: 0xA94E52),
        info: Color(hex: 0x496F8F), plum: Color(hex: 0x7A5C85), successStrong: Color(hex: 0x326454),
        warningStrong: Color(hex: 0x805C30), dangerStrong: Color(hex: 0x8C454C), infoStrong: Color(hex: 0x3F5F7D)
    )

    static let outpostDark = OutpostColors(
        background: Color(hex: 0x0B0F13), foreground: Color(hex: 0xF2F5F1), card: Color(hex: 0x111821),
        elevated: Color(hex: 0x182029), sidebar: Color(hex: 0x111821), code: Color(hex: 0x151C22),
        codeForeground: Color(hex: 0xCFD8D1), border: Color(hex: 0x28322E), borderStrong: Color(hex: 0x39453F),
        mutedForeground: Color(hex: 0xAAB4AE), faintForeground: Color(hex: 0x7E8983), accent: Color(hex: 0x76947D),
        accentStrong: Color(hex: 0x86A18D), accentSubtle: Color(hex: 0x1E3026), onAccent: Color(hex: 0x111821),
        success: Color(hex: 0x69A487), warning: Color(hex: 0xC99A5A), danger: Color(hex: 0xD6787C),
        info: Color(hex: 0x78A0BE), plum: Color(hex: 0xA88BB3), successStrong: Color(hex: 0x84B49C),
        warningStrong: Color(hex: 0xD1AC78), dangerStrong: Color(hex: 0xDC9193), infoStrong: Color(hex: 0x90B1C8)
    )

    static let boringLight = OutpostColors(
        background: Color(hex: 0xFCFCFC), foreground: Color(hex: 0x18181B), card: Color(hex: 0xFFFFFF),
        elevated: Color(hex: 0xF4F4F5), sidebar: Color(hex: 0xFAFAFA), code: Color(hex: 0xF4F4F5),
        codeForeground: Color(hex: 0x18181B), border: Color(hex: 0xE4E4E7), borderStrong: Color(hex: 0xD4D4D8),
        mutedForeground: Color(hex: 0x71717A), faintForeground: Color(hex: 0xA1A1AA), accent: Color(hex: 0x27272A),
        accentStrong: Color(hex: 0x09090B), accentSubtle: Color(hex: 0xF4F4F5), onAccent: Color(hex: 0xFFFFFF),
        success: Color(hex: 0x059669), warning: Color(hex: 0xD97706), danger: Color(hex: 0xDC2626),
        info: Color(hex: 0x2563EB), plum: Color(hex: 0xC026D3), successStrong: Color(hex: 0x097D59),
        warningStrong: Color(hex: 0xB2640A), dangerStrong: Color(hex: 0xB52324), infoStrong: Color(hex: 0x2254C1)
    )

    /// Borders stay translucent white so they adapt to the surface under them.
    static let boringDark = OutpostColors(
        background: Color(hex: 0x000000), foreground: Color(hex: 0xF5F5F5), card: Color(hex: 0x111111),
        elevated: Color(hex: 0x191A1D), sidebar: Color(hex: 0x111111), code: Color(hex: 0x141414),
        codeForeground: Color(hex: 0xE5E5E5), border: Color(hex: 0xFFFFFF, alpha: 0.08),
        borderStrong: Color(hex: 0xFFFFFF, alpha: 0.16), mutedForeground: Color(hex: 0xA3A3A3),
        faintForeground: Color(hex: 0x737373), accent: Color(hex: 0xE5E5E5), accentStrong: Color(hex: 0xFFFFFF),
        accentSubtle: Color(hex: 0x1F1F1F), onAccent: Color(hex: 0x111111), success: Color(hex: 0x34D399),
        warning: Color(hex: 0xFBBF24), danger: Color(hex: 0xF87171), info: Color(hex: 0x60A5FA),
        plum: Color(hex: 0xE879F9), successStrong: Color(hex: 0x5BDAAB), warningStrong: Color(hex: 0xFACA4E),
        dangerStrong: Color(hex: 0xF78B8B), infoStrong: Color(hex: 0x7EB5F9)
    )

    static func resolve(_ palette: OutpostPalette, _ scheme: ColorScheme, increasedContrast: Bool = false) -> OutpostColors {
        var c: OutpostColors = switch (palette, scheme) {
        case (.outpost, .dark): .outpostDark
        case (.outpost, _): .outpostLight
        case (.boring, .dark): .boringDark
        case (.boring, _): .boringLight
        }
        // iOS-only: faint text is below 4.5:1 on light surfaces, and hairlines are hard to see.
        if increasedContrast {
            c.faintForeground = c.mutedForeground
            c.border = c.borderStrong
        }
        return c
    }
}

extension URL {
    var isAgentSVG: Bool { ["svg", "svgz"].contains(pathExtension.lowercased()) }
}

extension Color {
    init?(agentHex: String?) {
        guard let agentHex, agentHex.count == 7, agentHex.first == "#",
              let rgb = UInt32(agentHex.dropFirst(), radix: 16) else { return nil }
        self.init(hex: rgb)
    }

    var agentHex: String? {
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
        guard UIColor(self).getRed(&r, green: &g, blue: &b, alpha: &a) else { return nil }
        func byte(_ value: CGFloat) -> Int { Int((min(max(value, 0), 1) * 255).rounded()) }
        return String(format: "#%02x%02x%02x", byte(r), byte(g), byte(b))
    }

    init(hex: UInt32, alpha: Double = 1) {
        self.init(.sRGB, red: Double((hex >> 16) & 0xFF) / 255, green: Double((hex >> 8) & 0xFF) / 255,
                  blue: Double(hex & 0xFF) / 255, opacity: alpha)
    }
}

private struct OutpostColorsKey: EnvironmentKey {
    static let defaultValue = OutpostColors.outpostDark
}

extension EnvironmentValues {
    var op: OutpostColors {
        get { self[OutpostColorsKey.self] }
        set { self[OutpostColorsKey.self] = newValue }
    }
}

/// Resolves the tokens for the current scheme and the account's palette, and injects them.
struct ThemedRoot<Content: View>: View {
    @Environment(\.colorScheme) private var scheme
    @Environment(\.colorSchemeContrast) private var contrast
    let palette: OutpostPalette
    @ViewBuilder var content: Content

    var body: some View {
        let c = OutpostColors.resolve(palette, scheme, increasedContrast: contrast == .increased)
        content
            .environment(\.op, c)
            .tint(c.foreground)
            .background(c.background.ignoresSafeArea())
    }
}

/// The six tones: what a status means, paired everywhere with a label or glyph, never colour alone.
enum OutpostTone: String, CaseIterable, Sendable {
    case success, warning, danger, info, accent, muted

    func color(_ c: OutpostColors) -> Color {
        switch self {
        case .success: c.success
        case .warning: c.warning
        case .danger: c.danger
        case .info: c.info
        case .accent: c.accent
        case .muted: c.mutedForeground
        }
    }

    func fill(_ c: OutpostColors) -> Color {
        self == .muted ? c.elevated : color(c).opacity(0.10)
    }
}
