import CryptoKit
import SwiftUI
import UIKit
import WebKit

enum DiagramKind: String, Sendable { case mermaid, svg }

struct Drawn: Sendable {
    let image: UIImage
    let size: CGSize
}

enum DiagramResult: Sendable {
    case ready(Drawn)
    case failed(String)
}

/// Draws Mermaid and SVG into bitmaps in one offscreen web view, after the web's Diagram and Drawing:
/// Mermaid in strict mode, an SVG only ever as an image, and each picture drawn once per source and theme.
@MainActor
final class DiagramRenderer: NSObject, WKNavigationDelegate {
    static let shared = DiagramRenderer()

    private var web: WKWebView?
    private var loaded: Task<WKWebView, Error>?
    private var mermaidReady: Task<Void, Error>?
    private var mermaidTheme: String?
    private var inFlight: [String: Task<DiagramResult, Never>] = [:]
    private var tail: Task<Void, Never>?
    /// Moves on at sign-out: a picture still being drawn for the account before is not kept.
    private var epoch = 0
    private var pageLoaded: CheckedContinuation<Void, Error>?
    private let memory = NSCache<NSString, Box>()
    private let folder: URL = {
        let url = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0].appending(path: "Diagrams")
        try? FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        return url
    }()

    private final class Box { let result: DiagramResult; init(_ r: DiagramResult) { result = r } }

    func forgetCached() {
        epoch += 1
        inFlight.removeAll()
        memory.removeAllObjects()
    }

    static func key(_ kind: DiagramKind, _ source: String, theme: String) -> String {
        let digest = SHA256.hash(data: Data("\(kind.rawValue)\n\(theme)\n\(source)".utf8))
        return digest.prefix(16).map { String(format: "%02x", $0) }.joined()
    }

    func cached(_ key: String) -> DiagramResult? {
        if let box = memory.object(forKey: key as NSString) { return box.result }
        guard let drawn = readDisk(key) else { return nil }
        memory.setObject(Box(.ready(drawn)), forKey: key as NSString)
        return .ready(drawn)
    }

    func render(_ kind: DiagramKind, _ source: String, theme: MermaidTheme) async -> DiagramResult {
        let key = Self.key(kind, source, theme: kind == .mermaid ? theme.json : "")
        if let hit = cached(key) { return hit }
        if let running = inFlight[key] { return await running.value }
        let previous = tail
        let started = epoch
        let task = Task<DiagramResult, Never> {
            _ = await previous?.value
            do {
                let drawn = try await draw(kind, source, theme: theme)
                if started == epoch { writeDisk(key, drawn) }
                return .ready(drawn)
            } catch {
                return .failed(Self.explain(error))
            }
        }
        inFlight[key] = task
        tail = Task { _ = await task.value }
        let result = await task.value
        guard started == epoch else { return result }
        inFlight[key] = nil
        memory.setObject(Box(result), forKey: key as NSString)
        return result
    }

    /// An image file read from the machine that UIKit cannot decode itself.
    func rasterize(svg: String) async throws -> Drawn {
        try await draw(.svg, svg, theme: nil)
    }

    private func draw(_ kind: DiagramKind, _ source: String, theme: MermaidTheme?) async throws -> Drawn {
        let web = try await page()
        var svg = source
        if kind == .mermaid, let theme {
            // Mermaid fetches an image node's address while laying out, before anything is sanitised.
            if source.range(of: #"\bimg\s*:|<img\b"#, options: [.regularExpression, .caseInsensitive]) != nil {
                throw Failure("Diagrams with images are not drawn.")
            }
            try await loadMermaid(web)
            let rendered = try await web.callAsyncJavaScript(
                "return await outpostMermaid(source, theme, id)",
                arguments: ["source": source, "theme": theme.json, "id": "d\(UUID().uuidString.prefix(8))"],
                contentWorld: .page)
            guard let text = rendered as? String else { throw Failure("Mermaid drew nothing.") }
            svg = text
        }
        let out = try await web.callAsyncJavaScript(
            "return await outpostRasterize(svg, scale)",
            arguments: ["svg": svg, "scale": Double(UIScreen.main.scale)],
            contentWorld: .page)
        guard let dict = out as? [String: Any], let url = dict["png"] as? String,
              let width = dict["width"] as? Double, let height = dict["height"] as? Double,
              let scale = dict["scale"] as? Double,
              let comma = url.firstIndex(of: ","), let data = Data(base64Encoded: String(url[url.index(after: comma)...])),
              let image = UIImage(data: data, scale: scale) else { throw Failure("The picture did not draw.") }
        return Drawn(image: image, size: CGSize(width: width, height: height))
    }

    private func page() async throws -> WKWebView {
        if let loaded { return try await loaded.value }
        let task = Task<WKWebView, Error> {
            let config = WKWebViewConfiguration()
            config.websiteDataStore = .nonPersistent()
            if let rules = try? await WKContentRuleListStore.default().compileContentRuleList(
                forIdentifier: "outpost.diagrams.offline",
                encodedContentRuleList: #"[{"trigger":{"url-filter":"^(https?|wss?|ftp|file)://"},"action":{"type":"block"}}]"#) {
                config.userContentController.add(rules)
            }
            let web = WKWebView(frame: CGRect(x: 0, y: 0, width: 800, height: 600), configuration: config)
            web.navigationDelegate = self
            self.web = web
            try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, Error>) in
                pageLoaded = continuation
                web.loadHTMLString(Self.html, baseURL: nil)
            }
            return web
        }
        loaded = task
        do { return try await task.value } catch { loaded = nil; throw error }
    }

    private func loadMermaid(_ web: WKWebView) async throws {
        if mermaidReady == nil {
            mermaidReady = Task {
                guard let url = Bundle.main.url(forResource: "mermaid.min", withExtension: "js"),
                      let script = try? String(contentsOf: url, encoding: .utf8) else { throw Failure("Mermaid is missing from the app.") }
                _ = try await web.evaluateJavaScript(script + "\n;true")
            }
        }
        do { try await mermaidReady!.value } catch { mermaidReady = nil; throw error }
    }

    nonisolated func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        Task { @MainActor in pageLoaded?.resume(); pageLoaded = nil }
    }

    nonisolated func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        Task { @MainActor in pageLoaded?.resume(throwing: error); pageLoaded = nil }
    }

    nonisolated func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        Task { @MainActor in loaded = nil; mermaidReady = nil; mermaidTheme = nil }
    }

    private func readDisk(_ key: String) -> Drawn? {
        let meta = folder.appending(path: "\(key).json"), png = folder.appending(path: "\(key).png")
        guard let data = try? Data(contentsOf: meta),
              let info = try? JSONDecoder().decode([String: Double].self, from: data),
              let w = info["w"], let h = info["h"], let s = info["s"],
              let bytes = try? Data(contentsOf: png), let image = UIImage(data: bytes, scale: s) else { return nil }
        return Drawn(image: image, size: CGSize(width: w, height: h))
    }

    private func writeDisk(_ key: String, _ drawn: Drawn) {
        guard let png = drawn.image.pngData(),
              let meta = try? JSONEncoder().encode(["w": drawn.size.width, "h": drawn.size.height, "s": drawn.image.scale]) else { return }
        try? png.write(to: folder.appending(path: "\(key).png"), options: .atomic)
        try? meta.write(to: folder.appending(path: "\(key).json"), options: .atomic)
    }

    struct Failure: LocalizedError {
        let message: String
        init(_ message: String) { self.message = message }
        var errorDescription: String? { message }
    }

    static func explain(_ error: Error) -> String {
        let ns = error as NSError
        let message = (ns.userInfo["WKJavaScriptExceptionMessage"] as? String) ?? error.localizedDescription
        return message.split(separator: "\n").prefix(2).joined(separator: " ").trimmingCharacters(in: .whitespaces)
    }

    private static let html = #"""
    <!doctype html><html><head><meta charset="utf-8"><style>body{margin:0;font-family:-apple-system,system-ui,sans-serif}</style></head><body><script>
    let themeKey = null
    async function outpostMermaid(source, theme, id) {
      if (themeKey !== theme) {
        mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', theme: 'base', themeVariables: JSON.parse(theme),
          fontFamily: '-apple-system, system-ui, sans-serif', htmlLabels: false, flowchart: { htmlLabels: false } })
        themeKey = theme
      }
      const { svg } = await mermaid.render(id, source)
      document.getElementById(id)?.remove()
      return svg
    }
    async function outpostRasterize(text, scale) {
      const doc = new DOMParser().parseFromString(text.trim(), 'image/svg+xml')
      const svg = doc.documentElement
      if (svg.nodeName.toLowerCase() !== 'svg' || doc.querySelector('parsererror')) throw new Error('This is not a complete SVG.')
      const px = (v) => (v && !String(v).includes('%') ? parseFloat(v) : NaN)
      const box = (svg.getAttribute('viewBox') || '').trim().split(/[\s,]+/).map(Number)
      let w = px(svg.getAttribute('width')), h = px(svg.getAttribute('height'))
      if (box.length === 4 && box.every(Number.isFinite)) {
        if (!(w > 0) && !(h > 0)) { w = box[2]; h = box[3] }
        else if (!(w > 0)) w = h * box[2] / box[3]
        else if (!(h > 0)) h = w * box[3] / box[2]
      }
      if (!(w > 0)) w = 300
      if (!(h > 0)) h = 150
      svg.setAttribute('width', w); svg.setAttribute('height', h)
      svg.style.removeProperty('max-width')
      const xml = new XMLSerializer().serializeToString(svg)
      const img = new Image()
      img.src = 'data:image/svg+xml;base64,' + btoa(unescape(encodeURIComponent(xml)))
      await img.decode()
      const s = Math.min(scale, 4096 / Math.max(w, h))
      const canvas = document.createElement('canvas')
      canvas.width = Math.round(w * s); canvas.height = Math.round(h * s)
      canvas.getContext('2d').drawImage(img, 0, 0, canvas.width, canvas.height)
      return { png: canvas.toDataURL('image/png'), width: w, height: h, scale: s }
    }
    </script></body></html>
    """#
}

/// Mermaid's colours from Outpost's tokens, as the web reads them from the page.
struct MermaidTheme: Sendable {
    let json: String

    init(_ c: OutpostColors) {
        func hex(_ color: Color) -> String {
            var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
            UIColor(color).getRed(&r, green: &g, blue: &b, alpha: &a)
            let byte = { (v: CGFloat) in Int((min(max(v, 0), 1) * 255).rounded()) }
            return a < 1 ? "rgba(\(byte(r)),\(byte(g)),\(byte(b)),\(String(format: "%.2f", a)))"
                : String(format: "#%02x%02x%02x", byte(r), byte(g), byte(b))
        }
        let vars: [(String, String)] = [
            ("background", hex(c.card)), ("primaryColor", hex(c.elevated)), ("primaryTextColor", hex(c.foreground)),
            ("primaryBorderColor", hex(c.borderStrong)), ("secondaryColor", hex(c.accentSubtle)),
            ("secondaryTextColor", hex(c.foreground)), ("secondaryBorderColor", hex(c.accent)),
            ("tertiaryColor", hex(c.card)), ("tertiaryTextColor", hex(c.foreground)), ("tertiaryBorderColor", hex(c.border)),
            ("lineColor", hex(c.mutedForeground)), ("textColor", hex(c.foreground)), ("mainBkg", hex(c.elevated)),
            ("nodeBorder", hex(c.borderStrong)), ("clusterBkg", hex(c.card)), ("clusterBorder", hex(c.border)),
            ("titleColor", hex(c.foreground)), ("edgeLabelBackground", hex(c.card)),
            ("actorBkg", hex(c.elevated)), ("actorBorder", hex(c.borderStrong)), ("actorTextColor", hex(c.foreground)),
            ("actorLineColor", hex(c.borderStrong)), ("signalColor", hex(c.mutedForeground)),
            ("signalTextColor", hex(c.foreground)), ("labelBoxBkgColor", hex(c.elevated)),
            ("labelBoxBorderColor", hex(c.borderStrong)), ("labelTextColor", hex(c.foreground)),
            ("loopTextColor", hex(c.mutedForeground)), ("noteBkgColor", hex(c.accentSubtle)),
            ("noteBorderColor", hex(c.accent)), ("noteTextColor", hex(c.foreground)),
            ("activationBkgColor", hex(c.accentSubtle)), ("activationBorderColor", hex(c.accent)),
            ("labelColor", hex(c.foreground)), ("altBackground", hex(c.card)), ("classText", hex(c.foreground)),
            ("attributeBackgroundColorOdd", hex(c.card)), ("attributeBackgroundColorEven", hex(c.elevated)),
            ("sectionBkgColor", hex(c.elevated)), ("altSectionBkgColor", hex(c.card)), ("gridColor", hex(c.border)),
            ("taskBkgColor", hex(c.accent)), ("taskBorderColor", hex(c.accentStrong)), ("taskTextColor", hex(c.onAccent)),
            ("taskTextDarkColor", hex(c.foreground)), ("doneTaskBkgColor", hex(c.borderStrong)),
            ("doneTaskBorderColor", hex(c.borderStrong)), ("activeTaskBkgColor", hex(c.accentSubtle)),
            ("activeTaskBorderColor", hex(c.accent)), ("critBkgColor", hex(c.danger)), ("critBorderColor", hex(c.danger)),
            ("todayLineColor", hex(c.info)), ("pie1", hex(c.accent)), ("pie2", hex(c.info)), ("pie3", hex(c.success)),
            ("pie4", hex(c.plum)), ("pie5", hex(c.warning)), ("pie6", hex(c.danger)), ("pieStrokeColor", hex(c.card)),
            ("pieOuterStrokeColor", hex(c.border)), ("pieTitleTextColor", hex(c.foreground)),
            ("pieSectionTextColor", hex(c.onAccent)), ("pieLegendTextColor", hex(c.foreground)), ("fontSize", "13px"),
        ]
        json = "{" + vars.map { "\"\($0.0)\":\"\($0.1)\"" }.joined(separator: ",") + "}"
    }
}

/// A Mermaid diagram or an SVG drawing in a reply. What was drawn last stays up while a new version draws.
struct DiagramView: View {
    let kind: DiagramKind
    let source: String
    @Environment(\.op) private var c
    @State private var done: (key: String, result: DiagramResult)?
    @State private var showSource = false
    @State private var big = false

    var body: some View {
        let text = source.trimmingCharacters(in: .whitespacesAndNewlines)
        let theme = MermaidTheme(c)
        let key = DiagramRenderer.key(kind, text, theme: kind == .mermaid ? theme.json : "")
        let state = done?.key == key ? done?.result : (DiagramRenderer.shared.cached(key) ?? done?.result)
        VStack(alignment: .leading, spacing: 4) {
            switch state {
            case .ready(let drawn)?:
                Button { big = true } label: {
                    Image(uiImage: drawn.image)
                        .resizable()
                        .accessibilityIgnoresInvertColors()
                        .aspectRatio(drawn.size, contentMode: .fit)
                        .frame(maxWidth: drawn.size.width, maxHeight: kind == .svg ? 384 : nil)
                        .frame(maxWidth: .infinity)
                        .padding(12)
                        .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.sm))
                        .opBorder(c.border, radius: OPRadius.sm)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(kind == .mermaid ? "Diagram" : "Drawing")
                .accessibilityHint("Opens it full screen")
                .contextMenu {
                    Button("Copy image", systemImage: "photo") { UIPasteboard.general.image = drawn.image }
                    Button("Copy source", systemImage: "doc.on.doc") { UIPasteboard.general.string = text }
                }
                .fullScreenCover(isPresented: $big) { ZoomedImage(image: drawn.image) }
                if showSource { CodeBlock(text: text) }
                Button(showSource ? "Hide source" : "Source") { showSource.toggle() }
                    .opFont(.caption2).foregroundStyle(c.mutedForeground)
                    .buttonStyle(.plain)
            case .failed(let message)?:
                CodeBlock(text: text)
                Text("The diagram did not draw: \(message)").opFont(.caption).foregroundStyle(c.danger)
            case nil:
                DrawingPending(label: kind == .mermaid ? "Drawing the diagram…" : "Drawing…")
            }
        }
        .task(id: key) {
            guard DiagramRenderer.shared.cached(key) == nil else { return }
            let result = await DiagramRenderer.shared.render(kind, text, theme: theme)
            done = (key, result)
        }
    }
}

struct DrawingPending: View {
    let label: String
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 8) {
            ProgressView().controlSize(.mini)
            Text(label).opFont(.caption).foregroundStyle(c.mutedForeground)
        }
        .padding(.horizontal, 12).padding(.vertical, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay(RoundedRectangle(cornerRadius: OPRadius.sm).strokeBorder(c.border, style: StrokeStyle(lineWidth: 1, dash: [4, 3])))
    }
}

/// Full screen, pinch to zoom, tap or swipe down to close.
struct ZoomedImage: View {
    let image: UIImage
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    var body: some View {
        ZoomScroll(image: image)
            .background(c.background.opacity(0.97))
            .ignoresSafeArea()
            .onTapGesture { dismiss() }
            .overlay(alignment: .topTrailing) {
                Button { dismiss() } label: {
                    Image(systemName: "xmark").font(.system(size: 14, weight: .medium)).foregroundStyle(c.foreground)
                        .frame(width: 36, height: 36)
                        .overlay(Circle().strokeBorder(c.border))
                }
                .padding(16)
                .accessibilityLabel("Close")
            }
    }
}

private struct ZoomScroll: UIViewRepresentable {
    let image: UIImage

    func makeUIView(context: Context) -> UIScrollView {
        let scroll = UIScrollView()
        scroll.delegate = context.coordinator
        scroll.maximumZoomScale = 6
        scroll.minimumZoomScale = 1
        scroll.showsHorizontalScrollIndicator = false
        scroll.showsVerticalScrollIndicator = false
        scroll.backgroundColor = .clear
        let view = UIImageView(image: image)
        view.contentMode = .scaleAspectFit
        view.translatesAutoresizingMaskIntoConstraints = false
        scroll.addSubview(view)
        NSLayoutConstraint.activate([
            view.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor),
            view.heightAnchor.constraint(equalTo: scroll.frameLayoutGuide.heightAnchor),
            view.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor),
            view.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor),
            view.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor),
            view.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor),
        ])
        context.coordinator.view = view
        return scroll
    }

    func updateUIView(_ scroll: UIScrollView, context: Context) {}

    func makeCoordinator() -> Coordinator { Coordinator() }

    final class Coordinator: NSObject, UIScrollViewDelegate {
        weak var view: UIView?
        func viewForZooming(in scrollView: UIScrollView) -> UIView? { view }
    }
}
