import SwiftUI
import UIKit

/// The terminal's own colours, light or dark with the app.
enum TerminalPalette {
    private static func pair(_ tones: (dark: UInt32, light: UInt32)) -> UIColor {
        UIColor { $0.userInterfaceStyle == .light ? UIColor(hex: tones.light) : UIColor(hex: tones.dark) }
    }

    static var background: UIColor { pair((0x000000, 0xFFFFFF)) }
    static var foreground: UIColor { pair((0xE5E5E5, 0x111111)) }
    static var selection: UIColor { pair((0x3A3A3A, 0xD9D9D9)) }
    static var caret: UIColor { pair((0xFFFFFF, 0x111111)) }
    static var chrome: Color { Color(uiColor: pair((0x0E0E0E, 0xF5F5F5))) }
    static var chromeText: Color { Color(uiColor: pair((0xFFFFFF, 0x111111))) }
    static var chromeMuted: Color { Color(uiColor: pair((0x8A8A8A, 0x666666))) }
    static var hairline: Color { Color(uiColor: pair((0x262626, 0xE5E5E5))) }
    static var note: Color { Color(uiColor: pair((0x6B6B6B, 0x999999))) }
    static var chip: Color { Color(uiColor: pair((0x262626, 0xE5E5E5))) }

    /// xterm.js's default ANSI colours.
    static let ansi: [UInt32] = [
        0x2E3436, 0xCC0000, 0x4E9A06, 0xC4A000, 0x3465A4, 0x75507B, 0x06989A, 0xD3D7CF,
        0x555753, 0xEF2929, 0x8AE234, 0xFCE94F, 0x729FCF, 0xAD7FA8, 0x34E2E2, 0xEEEEEC,
    ]

    /// Darker stand-ins on a light page, where yellow, cyan and white would wash out.
    static let lightAnsi: [UInt32] = [
        0x2E3436, 0xB42318, 0x1E7A36, 0x8A6100, 0x1F5FAD, 0x7A3E8C, 0x0B6E73, 0x6B7280,
        0x555753, 0xD92D20, 0x2E8B47, 0x9E7500, 0x2970CC, 0x8E4FA3, 0x0E8A90, 0x4B5563,
    ]

    static let fontSize: CGFloat = 12.5
}

extension UIColor {
    convenience init(hex: UInt32) {
        self.init(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255,
                  blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
    }
}
