import Observation
import OutpostModel
import SwiftTerm
import SwiftUI
import UIKit

extension TerminalPalette {
    static func swiftTermColors(light: Bool) -> [SwiftTerm.Color] {
        (light ? lightAnsi : ansi).map { rgb in
            func channel(_ shift: UInt32) -> UInt16 { UInt16((rgb >> shift) & 0xFF) * 257 }
            return SwiftTerm.Color(red: channel(16), green: channel(8), blue: channel(0))
        }
    }
}

/// One shell: its connection and its emulator. Held by the store or a session screen, never by a view,
/// so switching screens or tabs keeps the scrollback and the connection.
@MainActor @Observable
final class TerminalSession: Identifiable {
    let client: TerminalClient
    nonisolated let id: String
    private(set) var ctrl = StickyModifier()
    private(set) var alt = StickyModifier()
    @ObservationIgnored private var bridge: Bridge?
    @ObservationIgnored private var lastBell = Date.distantPast
    @ObservationIgnored private var appliedLight: Bool?
    @ObservationIgnored private var wantsLight = false
    @ObservationIgnored private(set) lazy var view: OutpostTerminalView = makeView()

    init(client: TerminalClient) {
        self.client = client
        id = client.id
    }

    isolated deinit {
        client.close()
    }

    func close() { client.close() }

    private func makeView() -> OutpostTerminalView {
        let view = OutpostTerminalView(frame: .zero)
        let bridge = Bridge(self)
        self.bridge = bridge
        view.terminalDelegate = bridge
        let regular = UIFont(name: "IBMPlexMono", size: TerminalPalette.fontSize) ?? .monospacedSystemFont(ofSize: TerminalPalette.fontSize, weight: .regular)
        let medium = UIFont(name: "IBMPlexMono-Medm", size: TerminalPalette.fontSize) ?? regular
        view.setFonts(normal: regular, bold: medium, italic: regular, boldItalic: medium)
        paint(view, light: false)
        view.optionAsMetaKey = true
        view.accessibilityLabel = "Terminal input"
        view.changeScrollback(5000)
        view.inputAccessoryView = HardwareKeyboard.shared.connected ? nil : KeyBarHost(session: self)
        view.onModifierReset = { [weak self] control in self?.systemKeyConsumed(control: control) }
        client.output = { [weak view] bytes in view?.feed(byteArray: ArraySlice(bytes)) }
        return view
    }

    /// SwiftTerm makes its terminal after the view, and colours set before then don't reach it.
    func applyScheme(light: Bool) {
        wantsLight = light
        applyColors()
    }

    private func applyColors() {
        guard appliedLight != wantsLight, view.terminalInputStateSnapshot() != nil else { return }
        appliedLight = wantsLight
        paint(view, light: wantsLight)
    }

    private func paint(_ view: OutpostTerminalView, light: Bool) {
        let traits = UITraitCollection(userInterfaceStyle: light ? .light : .dark)
        func resolved(_ color: UIColor) -> UIColor { color.resolvedColor(with: traits) }
        view.installColors(TerminalPalette.swiftTermColors(light: light))
        view.nativeBackgroundColor = resolved(TerminalPalette.background)
        view.nativeForegroundColor = resolved(TerminalPalette.foreground)
        view.selectedTextBackgroundColor = resolved(TerminalPalette.selection)
        view.caretColor = resolved(TerminalPalette.caret)
        view.caretTextColor = light ? .white : .black
        view.isOpaque = false
        view.layer.backgroundColor = resolved(TerminalPalette.background).cgColor
        view.keyboardAppearance = light ? .light : .dark
    }

    /// The view has its final size: open now, or follow the grid.
    func sized() {
        let size = view.terminalDimensions
        guard size.cols > 1, size.rows > 1, view.bounds.width > 0 else { return }
        applyColors()
        client.start(cols: size.cols, rows: size.rows)
    }

    // MARK: Keys

    func toggle(_ modifier: TerminalModifiers) {
        let now = ProcessInfo.processInfo.systemUptime
        if modifier == .control { ctrl.tap(at: now) } else { alt.tap(at: now) }
        UISelectionFeedbackGenerator().selectionChanged()
        mirrorModifiers()
    }

    func press(_ key: TerminalKey) {
        var modifiers: TerminalModifiers = []
        if ctrl.isOn { modifiers.insert(.control) }
        if alt.isOn { modifiers.insert(.alt) }
        let app = view.terminalInputStateSnapshot()?.applicationCursor ?? false
        client.send(Data(TerminalKeyEncoder.encode(key, modifiers: modifiers, applicationCursor: app)))
        ctrl.consume()
        alt.consume()
        mirrorModifiers()
    }

    func paste() {
        guard let text = UIPasteboard.general.string, !text.isEmpty else { return }
        view.pasteText(text)
    }

    func hideKeyboard() { _ = view.resignFirstResponder() }

    private func mirrorModifiers() {
        view.controlModifier = ctrl.isOn
        view.metaModifier = alt.isOn
    }

    private func systemKeyConsumed(control: Bool) {
        if control { ctrl.consume() } else { alt.consume() }
        if ctrl.state == .locked { view.controlModifier = true }
        if alt.state == .locked { view.metaModifier = true }
    }

    // MARK: Emulator callbacks

    fileprivate func send(_ data: ArraySlice<UInt8>) {
        client.send(Data(data))
    }

    fileprivate func bell() {
        guard Date().timeIntervalSince(lastBell) > 0.5, view.window != nil else { return }
        lastBell = Date()
        UINotificationFeedbackGenerator().notificationOccurred(.warning)
    }

    /// SwiftTerm's delegate, kept apart so the session's API stays small.
    private final class Bridge: TerminalViewDelegate {
        weak var session: TerminalSession?
        init(_ session: TerminalSession) { self.session = session }

        func sizeChanged(source: TerminalView, newCols: Int, newRows: Int) {
            guard let session else { return }
            if session.client.isStarted { session.client.resize(cols: newCols, rows: newRows) } else { session.sized() }
        }

        func setTerminalTitle(source: TerminalView, title: String) {}
        func hostCurrentDirectoryUpdate(source: TerminalView, directory: String?) {}
        func send(source: TerminalView, data: ArraySlice<UInt8>) { session?.send(data) }
        func scrolled(source: TerminalView, position: Double) {}
        func rangeChanged(source: TerminalView, startY: Int, endY: Int) {}
        func bell(source: TerminalView) { session?.bell() }
        func clipboardCopy(source: TerminalView, content: Data) {
            guard TerminalClipboard.accepts(bytes: content.count, onScreen: source.window != nil, focused: source.isFirstResponder),
                  UIApplication.shared.applicationState == .active else { return }
            if let text = String(data: content, encoding: .utf8) { UIPasteboard.general.string = text }
        }

        func requestOpenLink(source: TerminalView, request: TerminalLinkRequest) {
            guard let url = URL(string: request.link), ["http", "https"].contains(url.scheme?.lowercased() ?? "") else { return }
            UIApplication.shared.open(url)
        }
    }
}

/// SwiftTerm's view, telling us when a modifier it held for the system keyboard has been used.
final class OutpostTerminalView: TerminalView {
    var onModifierReset: ((_ control: Bool) -> Void)?

    override init(frame: CGRect) {
        super.init(frame: frame, font: nil)
        let center = NotificationCenter.default
        center.addObserver(self, selector: #selector(controlReset), name: .terminalViewControlModifierReset, object: self)
        center.addObserver(self, selector: #selector(metaReset), name: .terminalViewMetaModifierReset, object: self)
    }

    required init?(coder: NSCoder) { fatalError("not used") }

    @objc private func controlReset() { onModifierReset?(true) }
    @objc private func metaReset() { onModifierReset?(false) }
}
