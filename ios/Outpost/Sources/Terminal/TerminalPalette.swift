import SwiftUI
import UIKit

/// The terminal's own colours: dark in both appearances, as on the web.
enum TerminalPalette {
    static let background = UIColor(hex: 0x0B0F13)
    static let foreground = UIColor(hex: 0xD7DDD8)
    static let selection = UIColor(hex: 0x39453F)
    static let chrome = Color(hex: 0x111821)
    static let chromeText = Color(hex: 0xF1F5F9)
    static let chromeMuted = Color(hex: 0x90A1B9)
    static let hairline = Color(hex: 0x28322E)
    static let note = Color(hex: 0x62748E)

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
