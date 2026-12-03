import PhotosUI
import SwiftUI
import UIKit
import UniformTypeIdentifiers

enum ImageSource: CaseIterable, Identifiable {
    case photos, camera, files

    var id: Self { self }

    var label: String {
        switch self {
        case .photos: "Photo Library"
        case .camera: "Take Photo"
        case .files: "Choose File"
        }
    }

    var symbol: String {
        switch self {
        case .photos: "photo.on.rectangle"
        case .camera: "camera"
        case .files: "folder"
        }
    }

    @MainActor static var available: [ImageSource] {
        allCases.filter { $0 != .camera || UIImagePickerController.isSourceTypeAvailable(.camera) }
    }
}

struct ImagePickers: ViewModifier {
    @Binding var source: ImageSource?
    var maxCount = 10
    let attach: @MainActor (Data, UTType?) async -> Void
    @State private var picking: [PhotosPickerItem] = []

    func body(content: Content) -> some View {
        content
            .photosPicker(isPresented: shown(.photos), selection: $picking, maxSelectionCount: maxCount, matching: .images)
            .fullScreenCover(isPresented: shown(.camera)) {
                CameraPicker { image in
                    guard let data = image.jpegData(compressionQuality: 0.9) else { return }
                    Task { await attach(data, .jpeg) }
                }
                .ignoresSafeArea()
            }
            .fileImporter(isPresented: shown(.files), allowedContentTypes: [.image], allowsMultipleSelection: true) { result in
                guard case .success(let urls) = result else { return }
                for url in urls {
                    Task {
                        guard let (data, type) = await Self.read(url) else { return }
                        await attach(data, type)
                    }
                }
            }
            .onChange(of: picking) { _, items in
                guard !items.isEmpty else { return }
                picking = []
                for item in items {
                    Task {
                        guard let data = try? await item.loadTransferable(type: Data.self) else { return }
                        await attach(data, item.supportedContentTypes.first)
                    }
                }
            }
    }

    private func shown(_ which: ImageSource) -> Binding<Bool> {
        Binding(get: { source == which }, set: { if !$0, source == which { source = nil } })
    }

    nonisolated private static func read(_ url: URL) async -> (Data, UTType?)? {
        await Task.detached {
            let scoped = url.startAccessingSecurityScopedResource()
            defer { if scoped { url.stopAccessingSecurityScopedResource() } }
            guard let data = try? Data(contentsOf: url) else { return nil }
            let type = (try? url.resourceValues(forKeys: [.contentTypeKey]))?.contentType
                ?? UTType(filenameExtension: url.pathExtension)
            return (data, type)
        }.value
    }
}

extension View {
    func imagePickers(_ source: Binding<ImageSource?>, maxCount: Int = 10,
                      attach: @escaping @MainActor (Data, UTType?) async -> Void) -> some View {
        modifier(ImagePickers(source: source, maxCount: maxCount, attach: attach))
    }

    func failureReason(_ reason: String?) -> some View {
        modifier(FailureReason(reason: reason))
    }
}

private struct CameraPicker: UIViewControllerRepresentable {
    let onImage: (UIImage) -> Void
    @Environment(\.dismiss) private var dismiss

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeUIViewController(context: Context) -> UIImagePickerController {
        let picker = UIImagePickerController()
        picker.sourceType = .camera
        picker.mediaTypes = [UTType.image.identifier]
        picker.delegate = context.coordinator
        return picker
    }

    func updateUIViewController(_ picker: UIImagePickerController, context: Context) {
        context.coordinator.parent = self
    }

    @MainActor final class Coordinator: NSObject, UIImagePickerControllerDelegate, UINavigationControllerDelegate {
        var parent: CameraPicker

        init(_ parent: CameraPicker) { self.parent = parent }

        func imagePickerController(_ picker: UIImagePickerController,
                                   didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]) {
            if let image = info[.originalImage] as? UIImage { parent.onImage(image) }
            parent.dismiss()
        }

        func imagePickerControllerDidCancel(_ picker: UIImagePickerController) {
            parent.dismiss()
        }
    }
}

private struct FailureReason: ViewModifier {
    let reason: String?
    @State private var shown = false
    @Environment(\.op) private var c

    func body(content: Content) -> some View {
        content
            .contentShape(Rectangle())
            .onTapGesture { if reason != nil { shown = true } }
            .popover(isPresented: $shown, arrowEdge: .bottom) {
                Text(reason ?? "")
                    .opFont(.footnote)
                    .foregroundStyle(c.foreground)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: 260, alignment: .leading)
                    .padding(.horizontal, 12).padding(.vertical, 8)
                    .presentationCompactAdaptation(.popover)
                    .presentationBackground(c.card)
            }
    }
}
