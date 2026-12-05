import SwiftUI
import UIKit

/// A tap anywhere but a text input ends editing. Installed on the window because a SwiftUI tap gesture also fires
/// on the field being tapped, which drops the keyboard the tap just raised.
struct KeyboardDismissal: UIViewRepresentable {
    func makeUIView(context: Context) -> Installer { Installer() }
    func updateUIView(_ view: Installer, context: Context) {}

    final class Installer: UIView, UIGestureRecognizerDelegate {
        private lazy var tap: UITapGestureRecognizer = {
            let tap = UITapGestureRecognizer(target: self, action: #selector(tapped))
            tap.cancelsTouchesInView = false
            tap.delaysTouchesEnded = false
            tap.delegate = self
            return tap
        }()

        override func didMoveToWindow() {
            super.didMoveToWindow()
            tap.view?.removeGestureRecognizer(tap)
            window?.addGestureRecognizer(tap)
        }

        @objc private func tapped() { window?.endEditing(true) }

        func gestureRecognizer(_ recognizer: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
            guard let editing = UIResponder.current, !(editing is PromptTextView) else { return false }
            var view = touch.view
            while let v = view {
                if v is UIKeyInput { return false }
                view = v.superview
            }
            return true
        }

        func gestureRecognizer(_ recognizer: UIGestureRecognizer,
                               shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool { true }
    }
}

private extension UIResponder {
    private static weak var found: UIResponder?

    static var current: UIResponder? {
        found = nil
        UIApplication.shared.sendAction(#selector(reportSelf), to: nil, from: nil, for: nil)
        return found
    }

    @objc private func reportSelf() { UIResponder.found = self }
}
