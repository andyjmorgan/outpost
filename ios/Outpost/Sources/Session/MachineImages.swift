import SwiftUI
import UIKit

/// How an image on the machine is read: handed down from the session, so anything that draws Markdown can show a file the agent points at.
struct MachineImageLoader: Sendable {
    let load: @MainActor @Sendable (String) async throws -> UIImage
}

extension EnvironmentValues {
    @Entry var machineImages: MachineImageLoader?
}

/// An image on the machine: an attachment sent with a message, or a file an agent's reply points at.
struct MachineImage: View {
    let path: String
    var label: String?
    var wide = false
    @Environment(\.machineImages) private var loader
    @Environment(\.op) private var c
    @State private var image: UIImage?
    @State private var failed = false
    @State private var big = false

    var body: some View {
        Group {
            if let image {
                Button { big = true } label: {
                    Image(uiImage: image)
                        .resizable()
                        .accessibilityIgnoresInvertColors()
                        .aspectRatio(contentMode: .fit)
                        .frame(maxWidth: min(image.size.width, wide ? .infinity : 240), maxHeight: wide ? 320 : 160)
                        .clipShape(RoundedRectangle(cornerRadius: OPRadius.sm))
                        .opBorder(c.border, radius: OPRadius.sm)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(label ?? name)
                .accessibilityHint("Opens it full screen")
                .contextMenu {
                    Button("Copy image", systemImage: "photo") { UIPasteboard.general.image = image }
                    ShareLink(item: Image(uiImage: image), preview: SharePreview(name, image: Image(uiImage: image)))
                }
                .fullScreenCover(isPresented: $big) { ZoomedImage(image: image) }
            } else if failed {
                Text(label?.isEmpty == false ? label! : name)
                    .opFont(.monoSmall).foregroundStyle(c.faintForeground)
                    .padding(.horizontal, 8).padding(.vertical, 4)
                    .opBorder(c.border, radius: OPRadius.sm)
            } else {
                RoundedRectangle(cornerRadius: OPRadius.sm).fill(c.elevated)
                    .frame(width: 80, height: 80)
                    .opBorder(c.border, radius: OPRadius.sm)
                    .pulsing()
                    .accessibilityLabel("Loading \(name)")
            }
        }
        .task(id: path) {
            guard let loader else { failed = true; return }
            do { image = try await loader.load(path) } catch { failed = true }
        }
    }

    private var name: String { path.split(separator: "/").last.map(String.init) ?? "image" }
}
