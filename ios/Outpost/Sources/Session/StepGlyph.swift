import OutpostModel
import OutpostTransport
import SwiftUI
import UIKit

/// A step's picture: a glyph in the row's tint, a harness mark in its own colours, or a tool server's own icon.
enum StepGlyph: Hashable {
    case icon(OPIcon)
    case mark(String)
    case picture(ServerIcon)

    static func of(_ item: SessionItem, serverIcons: [String: ServerIcon] = [:]) -> StepGlyph? {
        if let uri = ToolIcons.picture(item, serverIcons: serverIcons) { return .picture(uri) }
        return ToolIcons.key(item, serverIcons: serverIcons).map(of(key:))
    }

    static func of(key: String) -> StepGlyph {
        switch key {
        case "python": .icon(.python)
        case "claude": .mark("HarnessClaude")
        case "codex": .mark("HarnessCodex")
        case "antigravity": .mark("HarnessGemini")
        case "grok": .mark("HarnessGrok")
        case "opencode": .mark("HarnessOpenCode")
        case "pi": .mark("HarnessPi")
        case "git": .icon(.git)
        case "github": .icon(.github)
        case "text-search": .icon(.textSearch)
        case "read": .icon(.eye)
        case "find": .icon(.folderSearch)
        case "package": .icon(.package)
        case "container": .icon(.container)
        case "globe": .icon(.globe)
        case "wait": .icon(.clock)
        case "go": .icon(.go)
        case "file_change": .icon(.filePen)
        case "tool": .icon(.wrench)
        default: .icon(.squareTerminal)
        }
    }

    var tints: Bool { if case .icon = self { true } else { false } }
}

struct StepGlyphView: View {
    let glyph: StepGlyph
    let size: CGFloat
    let tint: Color

    var body: some View {
        switch glyph {
        case .icon(let icon): icon.view(size: size).foregroundStyle(tint)
        case .mark(let name): Image(name).resizable().scaledToFit().frame(width: size, height: size)
        case .picture(let icon): ServerPicture(icon: icon, size: size, tint: tint)
        }
    }
}

private struct ServerPicture: View {
    let icon: ServerIcon
    let size: CGFloat
    let tint: Color
    @Environment(\.colorScheme) private var scheme
    @State private var image: UIImage?
    @State private var failed = false

    init(icon: ServerIcon, size: CGFloat, tint: Color) {
        self.icon = icon
        self.size = size
        self.tint = tint
        _image = State(initialValue: icon.dark == nil ? ServerPictures.shared.cached(icon.light) : nil)
    }

    private var uri: String { icon.uri(dark: scheme == .dark) }

    var body: some View {
        Group {
            if let image {
                Image(uiImage: image).resizable().interpolation(.high).scaledToFit()
            } else if failed {
                OPIcon.wrench.view(size: size).foregroundStyle(tint)
            } else {
                Color.clear
            }
        }
        .frame(width: size, height: size)
        .task(id: uri) {
            if icon.dark == nil, image != nil { return }
            image = ServerPictures.shared.cached(uri)
            if image == nil { image = await ServerPictures.shared.image(uri) }
            failed = image == nil
        }
    }
}

/// Tool server icons arrive as data URIs from the host; they are decoded here and never fetched from anywhere.
@MainActor
final class ServerPictures {
    static let shared = ServerPictures()
    private var images: [String: UIImage] = [:]
    private var bad: Set<String> = []

    func cached(_ uri: String) -> UIImage? { images[uri] }

    func image(_ uri: String) async -> UIImage? {
        if let hit = images[uri] { return hit }
        if bad.contains(uri) { return nil }
        var decoded: UIImage?
        if let (type, data) = Self.decode(uri) {
            if type.hasPrefix("image/svg") {
                decoded = try? await DiagramRenderer.shared.rasterize(svg: String(decoding: data, as: UTF8.self)).image
            } else {
                decoded = UIImage(data: data)
            }
        }
        if let decoded { images[uri] = decoded } else { bad.insert(uri) }
        return decoded
    }

    static func decode(_ uri: String) -> (String, Data)? {
        guard uri.hasPrefix("data:"), let comma = uri.firstIndex(of: ",") else { return nil }
        let meta = uri[uri.index(uri.startIndex, offsetBy: 5)..<comma]
        let payload = String(uri[uri.index(after: comma)...])
        let type = meta.split(separator: ";").first.map(String.init) ?? ""
        let data = meta.hasSuffix(";base64") ? Data(base64Encoded: payload) : payload.removingPercentEncoding.map { Data($0.utf8) }
        return data.map { (type, $0) }
    }
}
