import SwiftUI
import UIKit

/// The terminal's own colours: dark in both appearances, as on the web, in the chosen palette.
/// Read when a terminal opens, so one already open keeps its colours until it is opened again.
enum TerminalPalette {
    private static var boring: Bool {
        UserDefaults.standard.string(forKey: "outpost.palette") == OutpostPalette.boring.rawValue
    }

    static var background: UIColor { UIColor(hex: boring ? 0x000000 : 0x0B0F13) }
    static var foreground: UIColor { UIColor(hex: boring ? 0xE5E5E5 : 0xD7DDD8) }
    static var selection: UIColor { UIColor(hex: boring ? 0x3A3A3A : 0x39453F) }
    static var chrome: Color { Color(hex: boring ? 0x0E0E0E : 0x111821) }
    static var chromeText: Color { Color(hex: boring ? 0xFFFFFF : 0xF1F5F9) }
    static var chromeMuted: Color { Color(hex: boring ? 0x8A8A8A : 0x90A1B9) }
    static var hairline: Color { Color(hex: boring ? 0x262626 : 0x28322E) }
    static var note: Color { Color(hex: boring ? 0x6B6B6B : 0x62748E) }
    static var chip: Color { Color(hex: boring ? 0x262626 : 0x28322E) }

    /// xterm.js's default ANSI colours.
    static let ansi: [UInt32] = [
        0x2E3436, 0xCC0000, 0x4E9A06, 0xC4A000, 0x3465A4, 0x75507B, 0x06989A, 0xD3D7CF,
        0x555753, 0xEF2929, 0x8AE234, 0xFCE94F, 0x729FCF, 0xAD7FA8, 0x34E2E2, 0xEEEEEC,
    ]

    static let fontSize: CGFloat = 12.5
}

extension UIColor {
    convenience init(hex: UInt32) {
        self.init(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255,
                  blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
    }
}
