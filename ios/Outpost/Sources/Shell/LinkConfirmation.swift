import OutpostModel
import SwiftUI
import UIKit

/// Web pages open at once. Another app's link asks first, because session content is untrusted.
struct LinkConfirmation: ViewModifier {
    func body(content: Content) -> some View {
        content.environment(\.openURL, OpenURLAction { url in
            if WebLink.allows(url) { return .systemAction }
            guard WebLink.asksFirst(url) else { return .discarded }
            Self.ask(url)
            return .handled
        })
    }

    // From UIKit: a SwiftUI dialog on the root doesn't show over a pushed session.
    private static func ask(_ url: URL) {
        guard let window = UIApplication.shared.connectedScenes.compactMap({ ($0 as? UIWindowScene)?.keyWindow }).first,
              var top = window.rootViewController else { return }
        while let next = top.presentedViewController { top = next }
        let sheet = UIAlertController(title: "Open in another app?", message: url.absoluteString, preferredStyle: .actionSheet)
        sheet.addAction(UIAlertAction(title: "Open", style: .default) { _ in UIApplication.shared.open(url) })
        sheet.addAction(UIAlertAction(title: "Copy Link", style: .default) { _ in UIPasteboard.general.url = url })
        sheet.addAction(UIAlertAction(title: "Cancel", style: .cancel))
        if let popover = sheet.popoverPresentationController {
            popover.sourceView = window
            popover.sourceRect = CGRect(x: window.bounds.midX, y: window.bounds.midY, width: 0, height: 0)
            popover.permittedArrowDirections = []
        }
        top.present(sheet, animated: true)
    }
}
