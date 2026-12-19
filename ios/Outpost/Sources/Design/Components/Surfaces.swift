import OutpostModel
import OutpostTransport
import SwiftUI

// MARK: - Settings list

/// The Outpost settings look, not a stock Form: card, hairline, rows separated by full-width dividers.
struct OPSettingsCard<Content: View>: View {
    @ViewBuilder var content: Content
    @Environment(\.op) private var c

    var body: some View {
        VStack(spacing: 0) {
            Group(subviews: content) { rows in
                ForEach(Array(rows.enumerated()), id: \.offset) { index, row in
                    if index > 0 { Rectangle().fill(c.border).frame(height: 1) }
                    row
                }
            }
        }
        .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.lg))
        .opBorder(c.border, radius: OPRadius.lg)
    }
}

struct OPSettingsRow<Value: View>: View {
    let label: String
    var hint: String?
    @ViewBuilder var value: Value
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 16) {
                    labelText.layoutPriority(1)
                    Spacer(minLength: 0)
                    value
                }
                VStack(alignment: .leading, spacing: 4) {
                    labelText
                    value
                }
            }
            .frame(minHeight: 24)
            if let hint { Text(hint).opFont(.caption).foregroundStyle(c.faintForeground) }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .frame(minHeight: 44)
        .contentShape(Rectangle())
    }

    private var labelText: some View {
        Text(label).opFont(.callout).foregroundStyle(c.mutedForeground)
    }
}

/// A settings-row picker: value text and a chevron, opening a system menu.
struct OPPick<Option: Hashable>: View {
    let label: String
    @Binding var selection: Option
    let options: [(Option, String)]
    var danger = false
    var mono = false
    @Environment(\.op) private var c

    var body: some View {
        Menu {
            Picker(label, selection: $selection) {
                ForEach(options, id: \.0) { option in Text(option.1).tag(option.0) }
            }
        } label: {
            HStack(spacing: 4) {
                Text(options.first { $0.0 == selection }?.1 ?? "")
                    .opFont(mono ? .mono : .calloutMedium)
                    .foregroundStyle(danger ? c.danger : c.foreground)
                    .lineLimit(1)
                OPIcon.chevronsUpDown.view(size: OPSize.iconButton).foregroundStyle(c.faintForeground)
            }
            .opHitTarget()
        }
        .modifier(OPFocusRing(shape: RoundedRectangle(cornerRadius: OPRadius.md)))
        .accessibilityLabel(label)
        .sensoryFeedback(.selection, trigger: selection)
    }
}

/// Two option cards; the selected one has the accent-subtle fill and an accent border (the web draws it grey).
struct OPOptionCards<Option: Hashable, Card: View>: View {
    @Binding var selection: Option
    let options: [Option]
    let accessibilityLabel: String
    @ViewBuilder let card: (Option) -> Card
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 8) {
            ForEach(options, id: \.self) { option in
                let selected = option == selection
                Button { selection = option } label: {
                    card(option)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(12)
                        .background(selected ? c.accentSubtle : c.card, in: RoundedRectangle(cornerRadius: OPRadius.lg))
                        .opBorder(selected ? c.accent : c.border, radius: OPRadius.lg)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(selected ? .isSelected : [])
                .modifier(OPFocusRing(shape: RoundedRectangle(cornerRadius: OPRadius.lg)))
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(accessibilityLabel)
        .sensoryFeedback(.selection, trigger: selection)
    }
}

/// A 34 pt segmented radio whose options can carry a mark, which a stock segmented Picker draws poorly.
struct OPSegmented<Option: Hashable, Label: View>: View {
    @Binding var selection: Option
    let options: [Option]
    var disabled: Set<Option> = []
    @ViewBuilder let label: (Option) -> Label
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 0) {
            ForEach(options, id: \.self) { option in
                let selected = option == selection
                Button { selection = option } label: {
                    HStack(spacing: 6) { label(option) }
                        .opFont(.footnote)
                        .foregroundStyle(selected ? c.foreground : c.mutedForeground)
                        .padding(.horizontal, 10)
                        .frame(maxWidth: .infinity, minHeight: 28)
                        .background(selected ? c.elevated : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(disabled.contains(option))
                .opacity(disabled.contains(option) ? 0.4 : 1)
                .accessibilityAddTraits(selected ? .isSelected : [])
            }
        }
        .padding(2)
        .frame(minHeight: 34)
        .opBorder(c.border, radius: OPRadius.md)
        .sensoryFeedback(.selection, trigger: selection)
    }
}

// MARK: - Page header

struct OPPageHeader<Actions: View>: View {
    let title: String
    var eyebrow: String?
    var description: String?
    @ViewBuilder var actions: Actions
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.op) private var c

    var body: some View {
        HStack(alignment: regular ? .center : .top, spacing: regular ? 20 : 12) {
            VStack(alignment: .leading, spacing: 0) {
                if let eyebrow {
                    Text(eyebrow).opFont(.eyebrow).foregroundStyle(c.accent).padding(.bottom, regular ? 8 : 4)
                }
                Text(title).opFont(regular ? .title1 : .title3).foregroundStyle(c.foreground).lineLimit(1)
                    .accessibilityAddTraits(.isHeader)
                if let description {
                    Text(description).opFont(regular ? .body : .footnote).lineSpacing(regular ? 4 : 4)
                        .foregroundStyle(c.mutedForeground)
                        .padding(.top, regular ? 8 : 2)
                        .frame(maxWidth: OPSize.form, alignment: .leading)
                }
            }
            Spacer(minLength: 0)
            actions
        }
    }
}

/// Whether the layout is the regular (sidebar) one. Set from measured width, not horizontalSizeClass.
private struct LayoutIsRegularKey: EnvironmentKey {
    static let defaultValue = false
}

extension EnvironmentValues {
    var layoutIsRegular: Bool {
        get { self[LayoutIsRegularKey.self] }
        set { self[LayoutIsRegularKey.self] = newValue }
    }
}

// MARK: - List card

struct OPListCard<Content: View>: View {
    @ViewBuilder var content: Content
    @Environment(\.op) private var c

    var body: some View {
        VStack(spacing: 0) {
            Group(subviews: content) { rows in
                ForEach(Array(rows.enumerated()), id: \.offset) { index, row in
                    if index > 0 { Rectangle().fill(c.border).frame(height: 1) }
                    row
                }
            }
        }
        .background(c.card)
        .clipShape(RoundedRectangle(cornerRadius: OPRadius.xl))
        .opBorder(c.border, radius: OPRadius.xl)
    }
}

/// Rows with hairlines between them and no card around them.
struct OPPlainList<Content: View>: View {
    var inset: CGFloat = 0
    @ViewBuilder var content: Content
    @Environment(\.op) private var c

    var body: some View {
        VStack(spacing: 0) {
            Group(subviews: content) { rows in
                ForEach(Array(rows.enumerated()), id: \.offset) { index, row in
                    if index > 0 { Rectangle().fill(c.border).frame(height: 0.5).padding(.leading, inset) }
                    row
                }
            }
        }
    }
}

/// A whole-row button: fills elevated at 45% while pressed or hovered.
struct OPRowButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        Styled(configuration: configuration)
    }

    private struct Styled: View {
        let configuration: Configuration
        @Environment(\.op) private var c
        @State private var hovering = false

        var body: some View {
            configuration.label
                .frame(minHeight: OPSize.hitTarget)
                .background(configuration.isPressed || hovering ? c.elevated.opacity(0.45) : .clear)
                .contentShape(Rectangle())
                .onHover { hovering = $0 }
                .modifier(OPFocusRing(shape: Rectangle()))
        }
    }
}

struct OPListEmpty<Action: View>: View {
    let icon: OPIcon
    let title: String
    var hint: String?
    @ViewBuilder var action: Action
    @Environment(\.op) private var c

    var body: some View {
        VStack(spacing: 0) {
            icon.view(size: OPSize.iconLarge)
                .foregroundStyle(c.mutedForeground)
                .frame(width: 44, height: 44)
                .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.xl))
            Text(title).opFont(.bodyMedium).foregroundStyle(c.foreground).padding(.top, 16)
            if let hint {
                Text(hint).opFont(.footnote).foregroundStyle(c.mutedForeground)
                    .multilineTextAlignment(.center).frame(maxWidth: 320).padding(.top, 4)
            }
            action.padding(.top, 20)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, OPSpace.block)
        .padding(.horizontal, OPSpace.gutter)
        .accessibilityElement(children: .combine)
    }
}

// MARK: - Harness and session marks

enum Harness: String, CaseIterable, Sendable {
    case claude, codex
    case gemini = "antigravity"
    case grok, opencode, pi

    init(_ raw: String) { self = Harness(rawValue: raw) ?? .claude }

    var displayName: String {
        switch self {
        case .claude: "Claude Code"
        case .codex: "Codex"
        case .gemini: "Gemini"
        case .grok: "Grok"
        case .opencode: "OpenCode"
        case .pi: "Pi"
        }
    }

    var shortName: String { self == .claude ? "Claude" : displayName }

    var mark: String {
        switch self {
        case .claude: "HarnessClaude"
        case .codex: "HarnessCodex"
        case .gemini: "HarnessGemini"
        case .grok: "HarnessGrok"
        case .opencode: "HarnessOpenCode"
        case .pi: "HarnessPi"
        }
    }
}

enum OPMarkSize {
    case inline, sm, xs, md, lg, row

    var frame: CGSize {
        switch self {
        case .inline: CGSize(width: 20, height: 28)
        case .sm: CGSize(width: 24, height: 24)
        case .xs: CGSize(width: 28, height: 28)
        case .md: CGSize(width: 36, height: 36)
        case .lg: CGSize(width: 40, height: 40)
        case .row: CGSize(width: 44, height: 44)
        }
    }

    var mark: CGFloat {
        switch self {
        case .inline, .md: 18
        case .sm: 12
        case .xs: 14
        case .lg: 24
        case .row: 40
        }
    }

    var radius: CGFloat {
        switch self {
        case .inline: 0
        case .sm: 4
        case .xs: 6
        case .md, .lg, .row: 8
        }
    }
}

/// Three dots that breathe in turn: a 1.4 s loop each, 0.2 s apart. Static under Reduce Motion.
/// Phase animations run in the render server, so the app isn't redrawn every frame while a session works.
struct OPPulseDots: View {
    var dot: CGFloat = 4
    var color: Color?
    @Environment(\.op) private var c
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        HStack(spacing: dot * 0.75) {
            ForEach(0..<3) { i in
                PulseDot(size: dot, color: color ?? c.accent, delay: Double(i) * 0.2, still: reduceMotion)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("working")
    }
}

private struct PulseDot: View {
    let size: CGFloat
    let color: Color
    let delay: Double
    let still: Bool
    @State private var started = false

    private enum Phase: CaseIterable { case rest, peak, fall, hold }

    var body: some View {
        let circle = Circle().fill(color).frame(width: size, height: size)
        if still || !started {
            circle.scaleEffect(still ? 1 : 0.8).opacity(still ? 1 : 0.3)
                .task { try? await Task.sleep(for: .seconds(delay)); started = true }
        } else {
            circle.phaseAnimator(Phase.allCases) { view, phase in
                view.scaleEffect(phase == .peak ? 1.2 : 0.8).opacity(phase == .peak ? 1 : 0.3)
            } animation: { phase in
                switch phase {
                case .peak: .linear(duration: 0.56)
                case .fall: .linear(duration: 0.56)
                case .hold: .linear(duration: 0.28)
                case .rest: nil
                }
            }
        }
    }
}

struct OPAgentIcon: View {
    let name: String
    let url: URL?
    let side: CGFloat
    var iconColor: String?
    @Environment(\.colorScheme) private var scheme

    private var ink: Color { Color(agentHex: iconColor) ?? (scheme == .dark ? OutpostColors.dark : OutpostColors.light).mutedForeground }

    var body: some View {
        ZStack {
            if let image = image ?? url.flatMap(AgentIcons.shared.cached) {
                Image(uiImage: image).renderingMode(url?.isAgentSVG == true ? .template : .original).resizable().scaledToFit()
                    .foregroundStyle(ink)
                    .padding(side * 0.06)
            } else {
                initial
            }
        }
        .frame(width: side, height: side)
        .task(id: url) {
            guard let url, url.scheme == "https" else { image = nil; return }
            image = await AgentIcons.shared.image(url)
        }
    }

    @State private var image: UIImage?

    private var initial: some View {
        Text(name.trimmingCharacters(in: .whitespaces).first.map(String.init) ?? "")
            .font(.custom(OPFont.Face.sansSemiBold, fixedSize: (side * 0.75).rounded()))
            .foregroundStyle(ink)
    }
}

/// Agent icons from the web, drawn once each; an SVG is drawn by the offline diagram renderer.
@MainActor
final class AgentIcons {
    static let shared = AgentIcons()
    private var done: [URL: UIImage] = [:]
    private var failed: Set<URL> = []
    private var running: [URL: Task<UIImage?, Never>] = [:]

    func cached(_ url: URL) -> UIImage? { done[url] }

    func image(_ url: URL) async -> UIImage? {
        if let hit = done[url] { return hit }
        if failed.contains(url) { return nil }
        if let task = running[url] { return await task.value }
        let task = Task<UIImage?, Never> {
            // Icons are replaced in place under "immutable" headers, so ask once a launch whether the copy kept is still current.
            var request = URLRequest(url: url, cachePolicy: .reloadRevalidatingCacheData, timeoutInterval: 15)
            request.setValue(nil, forHTTPHeaderField: "Referer")
            var kept = request
            kept.cachePolicy = .returnCacheDataDontLoad
            var fetched = try? await URLSession.shared.data(for: request)
            if fetched == nil { fetched = try? await URLSession.shared.data(for: kept) }
            guard let (data, response) = fetched,
                  (response as? HTTPURLResponse).map({ (200..<300).contains($0.statusCode) }) ?? false,
                  data.count < 512 * 1024 else { return nil }
            if let image = UIImage(data: data) { return image }
            guard let text = String(data: data, encoding: .utf8), text.contains("<svg") else { return nil }
            return try? await DiagramRenderer.shared.rasterize(svg: text).image
        }
        running[url] = task
        let image = await task.value
        running[url] = nil
        if let image { done[url] = image } else { failed.insert(url) }
        return image
    }
}

/// A harness or named-agent mark, with working dots and a background-task count.
struct OPSessionIcon: View {
    let harness: Harness
    var agent: (name: String, iconURL: URL?, iconColor: String?)?
    var size: OPMarkSize = .md
    var tinted = true
    var dim = false
    var working = false
    var count = 0
    @Environment(\.op) private var c

    var body: some View {
        ZStack {
            Group {
                if let agent {
                    OPAgentIcon(name: agent.name, url: agent.iconURL, side: min(size.mark * 1.35, size.frame.width), iconColor: agent.iconColor)
                } else {
                    Image(harness.mark)
                        .resizable().scaledToFit()
                        .frame(width: size.mark, height: size.mark)
                        .opacity(dim ? 0.6 : 1)
                        .accessibilityIgnoresInvertColors(true)
                }
            }
            .offset(y: working ? -2 : 0)
            if working {
                OPPulseDots(dot: 3).frame(maxHeight: .infinity, alignment: .bottom).padding(.bottom, 2)
            }
        }
        .frame(width: size.frame.width, height: size.frame.height)
        .background(tinted && agent == nil && size != .inline ? (harness == .claude ? c.plum : c.info).opacity(0.10) : .clear,
                    in: RoundedRectangle(cornerRadius: size.radius))
        .overlay(alignment: .topTrailing) {
            if count > 0 {
                Text("\(count)").opFont(.monoTiny).foregroundStyle(.white)
                    .padding(.horizontal, 3)
                    .frame(minWidth: 14, minHeight: 14)
                    .background(c.info, in: Capsule())
                    .overlay(Capsule().stroke(c.background, lineWidth: 2))
                    .offset(x: 4, y: -4)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(agent?.name ?? harness.displayName)
        .accessibilityValue([working ? "working" : nil, count > 0 ? "\(count) in background" : nil]
            .compactMap { $0 }.joined(separator: ", "))
    }
}

// MARK: - Logo

struct OPLogo: View {
    var compact = false
    var markSize: CGFloat = 32
    @Environment(\.colorScheme) private var scheme
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 10) {
            Image("BrandMark").resizable().scaledToFit()
                .frame(width: markSize, height: markSize)
                .clipShape(RoundedRectangle(cornerRadius: markSize * 0.21, style: .continuous))
                .shadow(color: scheme == .light ? .black.opacity(0.15) : .clear, radius: 1, x: 0, y: 1)
                .accessibilityHidden(true)
                .accessibilityIgnoresInvertColors(true)
            if !compact {
                Text("Outpost").opFont(.headline).tracking(-0.4).foregroundStyle(c.foreground)
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Outpost")
    }
}

// MARK: - JSON tree

/// A folding JSON tree. Keys stay in the order received, so values come from the raw text, not a dictionary.
struct OPJsonTree: View {
    let value: OrderedJSON
    var openDepth = Int.max
    @Environment(\.op) private var c

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            OPJsonNode(name: nil, value: value, last: true, depth: 0, openDepth: openDepth).padding(8)
        }
        .background(c.code, in: RoundedRectangle(cornerRadius: OPRadius.sm))
    }
}

/// JSON that keeps object key order, for display.
indirect enum OrderedJSON: Hashable {
    case string(String), number(String), bool(Bool), null
    case array([OrderedJSON])
    case object([Pair])

    struct Pair: Hashable {
        let key: String
        let value: OrderedJSON
    }

    static func parse(_ text: String) -> OrderedJSON? {
        var parser = OrderedJSONParser(Array(text.utf8))
        return try? parser.value()
    }
}

private struct OrderedJSONParser {
    static let maxDepth = 64
    let bytes: [UInt8]
    var i = 0
    var depth = 0
    struct Bad: Error {}

    init(_ bytes: [UInt8]) { self.bytes = bytes }

    mutating func skip() { while i < bytes.count, [0x20, 0x0A, 0x0D, 0x09].contains(bytes[i]) { i += 1 } }

    mutating func value() throws -> OrderedJSON {
        skip()
        guard i < bytes.count else { throw Bad() }
        let opens = bytes[i] == UInt8(ascii: "{") || bytes[i] == UInt8(ascii: "[")
        if opens {
            guard depth < Self.maxDepth else { return try leaf() }
            depth += 1
        }
        defer { if opens { depth -= 1 } }
        switch bytes[i] {
        case UInt8(ascii: "{"):
            i += 1
            var pairs: [OrderedJSON.Pair] = []
            skip()
            if i < bytes.count, bytes[i] == UInt8(ascii: "}") { i += 1; return .object(pairs) }
            while true {
                skip()
                guard case .string(let key) = try value() else { throw Bad() }
                skip()
                guard i < bytes.count, bytes[i] == UInt8(ascii: ":") else { throw Bad() }
                i += 1
                pairs.append(.init(key: key, value: try value()))
                skip()
                guard i < bytes.count else { throw Bad() }
                if bytes[i] == UInt8(ascii: ",") { i += 1; continue }
                if bytes[i] == UInt8(ascii: "}") { i += 1; return .object(pairs) }
                throw Bad()
            }
        case UInt8(ascii: "["):
            i += 1
            var items: [OrderedJSON] = []
            skip()
            if i < bytes.count, bytes[i] == UInt8(ascii: "]") { i += 1; return .array(items) }
            while true {
                items.append(try value())
                skip()
                guard i < bytes.count else { throw Bad() }
                if bytes[i] == UInt8(ascii: ",") { i += 1; continue }
                if bytes[i] == UInt8(ascii: "]") { i += 1; return .array(items) }
                throw Bad()
            }
        case UInt8(ascii: "\""):
            let start = i
            i += 1
            while i < bytes.count, bytes[i] != UInt8(ascii: "\"") { i += bytes[i] == UInt8(ascii: "\\") ? 2 : 1 }
            i += 1
            let raw = Data(bytes[start..<min(i, bytes.count)])
            return .string((try? JSONDecoder().decode(String.self, from: raw)) ?? "")
        case UInt8(ascii: "t"): i += 4; return .bool(true)
        case UInt8(ascii: "f"): i += 5; return .bool(false)
        case UInt8(ascii: "n"): i += 4; return .null
        default:
            let start = i
            while i < bytes.count, !",]} \n\r\t".utf8.contains(bytes[i]) { i += 1 }
            return .number(String(decoding: bytes[start..<i], as: UTF8.self))
        }
    }

    /// Nesting past the cap is shown as its raw text, so crafted input can't exhaust the stack.
    mutating func leaf() throws -> OrderedJSON {
        let start = i
        var open = 0
        var inString = false
        while i < bytes.count {
            let b = bytes[i]
            i += 1
            if inString {
                if b == UInt8(ascii: "\\") { i += 1 } else if b == UInt8(ascii: "\"") { inString = false }
            } else if b == UInt8(ascii: "\"") {
                inString = true
            } else if b == UInt8(ascii: "{") || b == UInt8(ascii: "[") {
                open += 1
            } else if b == UInt8(ascii: "}") || b == UInt8(ascii: "]") {
                open -= 1
                if open == 0 { return .string(String(decoding: bytes[start..<i], as: UTF8.self)) }
            }
        }
        throw Bad()
    }
}

private struct OPJsonNode: View {
    let name: String?
    let value: OrderedJSON
    let last: Bool
    let depth: Int
    let openDepth: Int
    @State private var open: Bool
    @Environment(\.op) private var c

    init(name: String?, value: OrderedJSON, last: Bool, depth: Int, openDepth: Int) {
        self.name = name
        self.value = value
        self.last = last
        self.depth = depth
        self.openDepth = openDepth
        let count = switch value {
        case .array(let items): items.count
        case .object(let pairs): pairs.count
        default: 0
        }
        _open = State(initialValue: openDepth == .max || (depth < openDepth && count <= 200))
    }

    var body: some View {
        switch value {
        case .array(let items):
            branch(count: items.count, noun: "items", openBracket: "[", closeBracket: "]") {
                ForEach(Array(items.enumerated()), id: \.offset) { index, item in
                    OPJsonNode(name: nil, value: item, last: index == items.count - 1, depth: depth + 1, openDepth: openDepth)
                }
            }
        case .object(let pairs):
            branch(count: pairs.count, noun: "keys", openBracket: "{", closeBracket: "}") {
                ForEach(Array(pairs.enumerated()), id: \.offset) { index, pair in
                    OPJsonNode(name: pair.key, value: pair.value, last: index == pairs.count - 1, depth: depth + 1, openDepth: openDepth)
                }
            }
        default:
            leaf.opFont(.monoSmall).frame(minHeight: 18, alignment: .leading)
                .accessibilityLabel("\(name ?? "value"): \(plain)")
        }
    }

    private var keyText: Text {
        guard let name else { return Text("") }
        return Text("\(name)").foregroundStyle(c.foreground) + Text(": ").foregroundStyle(c.faintForeground)
    }

    private var leaf: Text {
        let comma = last ? Text("") : Text(",").foregroundStyle(c.faintForeground)
        return keyText + valueText + comma
    }

    private var valueText: Text {
        switch value {
        case .string(let s): Text("\"\(s)\"").foregroundStyle(c.success)
        case .number(let n): Text(n).foregroundStyle(c.info)
        case .bool(let b): Text(b ? "true" : "false").foregroundStyle(c.plum)
        case .null: Text("null").foregroundStyle(c.faintForeground)
        default: Text("")
        }
    }

    private var plain: String {
        switch value {
        case .string(let s): s
        case .number(let n): n
        case .bool(let b): b ? "true" : "false"
        default: "null"
        }
    }

    @ViewBuilder
    private func branch<Children: View>(count: Int, noun: String, openBracket: String, closeBracket: String,
                                        @ViewBuilder children: () -> Children) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Button { open.toggle() } label: {
                HStack(spacing: 2) {
                    OPIcon.chevronRight.view(size: 10)
                        .rotationEffect(.degrees(open ? 90 : 0))
                        .animation(OPMotion.fast, value: open)
                        .foregroundStyle(c.faintForeground)
                    (keyText + Text(openBracket).foregroundStyle(c.faintForeground)
                        + (open ? Text("") : Text(" \(count) \(noun) ").foregroundStyle(c.faintForeground)
                            + Text(closeBracket).foregroundStyle(c.faintForeground)
                            + (last ? Text("") : Text(",").foregroundStyle(c.faintForeground))))
                }
                .opFont(.monoSmall)
                .frame(minHeight: 28, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("\(name ?? "value"), \(noun == "keys" ? "object" : "array"), \(count) \(noun), \(open ? "expanded" : "collapsed")")
            if open {
                VStack(alignment: .leading, spacing: 0) { children() }
                    .padding(.leading, 8)
                    .overlay(alignment: .leading) { Rectangle().fill(c.border).frame(width: 1) }
                    .padding(.leading, 7)
                Text(closeBracket + (last ? "" : ",")).opFont(.monoSmall).foregroundStyle(c.faintForeground)
                    .frame(minHeight: 18, alignment: .leading)
            }
        }
    }
}

/// The 6 pt info spot on a worker session, or Inbox note, the person hasn't read.
struct UnreadSpot: View {
    @Environment(\.op) private var c

    var body: some View {
        Circle().fill(c.info).frame(width: OPSize.dot, height: OPSize.dot).accessibilityLabel("Unread")
    }
}

/// The count on the Inbox tray: open questions and unread notes together, warning while a question is open and info for
/// notes alone.
struct InboxCount: View {
    let count: Int
    let question: Bool
    @Environment(\.op) private var c

    var body: some View {
        Text(Inbox.badge(count)).opFont(.caption2).monospacedDigit()
            .foregroundStyle(c.onAccent)
            .padding(.horizontal, 4).frame(minWidth: 15, minHeight: 15)
            .background(question ? c.warning : c.info, in: Capsule())
            .accessibilityHidden(true)
    }
}
