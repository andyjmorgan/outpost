import OutpostModel
import SwiftUI
import UIKit

/// Web pages open at once. Another app's link asks first, because session content is untrusted.
struct LinkConfirmation: ViewModifier {
    @State private var pending: URL?

    func body(content: Content) -> some View {
        content
            .environment(\.openURL, OpenURLAction { url in
                if WebLink.allows(url) { return .systemAction }
                guard WebLink.asksFirst(url) else { return .discarded }
                pending = url
                return .handled
            })
            .confirmationDialog("Open in another app?", isPresented: Binding(get: { pending != nil }, set: { if !$0 { pending = nil } }),
                                titleVisibility: .visible, presenting: pending) { url in
                Button("Open") { UIApplication.shared.open(url) }
                Button("Copy Link") { UIPasteboard.general.url = url }
                Button("Cancel", role: .cancel) {}
            } message: { url in
                Text(url.absoluteString)
            }
    }
}
