import SwiftUI
import UIKit
import UniformTypeIdentifiers

/// Multi-line prompt text. A `UITextView` because SwiftUI's fields can't turn off smart quotes and dashes
/// (`--flag` must stay `--flag`) and can't tell a hardware Return from the soft keyboard's.
struct PromptField: UIViewRepresentable {
    enum Submit {
        case onReturn(() -> Void)
        case onCommandReturn(() -> Void)
    }

    @Binding var text: String
    @Binding var focused: Bool
    let placeholder: String
    var font: OPFont = .prose
    var lines: ClosedRange<Int>? = 1...8
    var minimumLines = 3
    var enabled = true
    let submit: Submit
    var onEscape: (() -> Void)?
    var onImages: (([(Data, UTType?)]) -> Void)?

    var onSelection: ((NSRange) -> Void)?
    var caretRequest: CaretRequest?
    var onCompletionKey: ((UIKeyboardHIDUsage) -> Bool)?

    struct CaretRequest: Equatable {
        let id = UUID()
        let offset: Int
    }

    @Environment(\.op) private var c
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Environment(\.isEnabled) private var isEnabled

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeUIView(context: Context) -> PromptTextView {
        let view = PromptTextView()
        view.delegate = context.coordinator
        view.backgroundColor = .clear
        view.textContainerInset = .zero
        view.textContainer.lineFragmentPadding = 0
        view.smartQuotesType = .no
        view.smartDashesType = .no
        view.smartInsertDeleteType = .no
        view.autocapitalizationType = .sentences
        view.autocorrectionType = .default
        view.spellCheckingType = .default
        view.returnKeyType = .default
        view.keyboardDismissMode = .none
        view.adjustsFontForContentSizeCategory = false
        view.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        view.setContentHuggingPriority(.defaultLow, for: .horizontal)
        return view
    }

    func updateUIView(_ view: PromptTextView, context: Context) {
        context.coordinator.parent = self
        context.coordinator.updating = true
        defer { context.coordinator.updating = false }
        let enabled = enabled && isEnabled
        let uiFont = font.uiFont(for: UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(dynamicTypeSize)))
        let lineHeight = (font.spec.lineHeight * uiFont.pointSize / font.spec.size).rounded()
        let paragraph = NSMutableParagraphStyle()
        paragraph.minimumLineHeight = lineHeight
        paragraph.maximumLineHeight = lineHeight
        let attributes: [NSAttributedString.Key: Any] = [
            .font: uiFont,
            .foregroundColor: UIColor(c.foreground),
            .paragraphStyle: paragraph,
            .baselineOffset: (lineHeight - uiFont.lineHeight) / 4,
        ]
        let style = Style(pointSize: uiFont.pointSize, foreground: c.foreground)
        let styleChanged = view.style != style
        view.style = style
        let placeholderStyle = Placeholder(text: placeholder, pointSize: uiFont.pointSize, color: c.faintForeground)
        let placeholderChanged = view.placeholderStyle != placeholderStyle
        view.placeholderStyle = placeholderStyle
        view.lineHeight = lineHeight
        view.typingAttributes = attributes
        // A clear (after Send) wins over the keyboard's unconfirmed suggestion.
        if text.isEmpty, view.markedTextRange != nil { view.unmarkText() }
        if view.markedTextRange == nil, view.text != text || styleChanged {
            let selection = view.selectedRange
            view.attributedText = NSAttributedString(string: text, attributes: attributes)
            let length = (text as NSString).length
            view.selectedRange = NSRange(location: min(selection.location, length), length: 0)
            view.invalidateIntrinsicContentSize()
        }
        if let request = caretRequest, context.coordinator.appliedCaret != request.id {
            context.coordinator.appliedCaret = request.id
            view.selectedRange = NSRange(location: min(request.offset, (text as NSString).length), length: 0)
        }
        if placeholderChanged {
            let truncating = paragraph.mutableCopy() as! NSMutableParagraphStyle
            truncating.lineBreakMode = .byTruncatingTail
            var faint = attributes
            faint[.foregroundColor] = UIColor(c.faintForeground)
            faint[.paragraphStyle] = truncating
            view.placeholder.attributedText = NSAttributedString(string: placeholder, attributes: faint)
            view.setNeedsLayout()
        }
        view.tintColor = UIColor(c.accent)
        view.isEditable = enabled
        view.isSelectable = enabled
        view.alpha = enabled ? 1 : 0.5

        let single = lines?.upperBound == 1
        if view.textContainer.maximumNumberOfLines != (single ? 1 : 0) {
            view.textContainer.maximumNumberOfLines = single ? 1 : 0
            view.textContainer.lineBreakMode = single ? .byTruncatingTail : .byWordWrapping
            view.invalidateIntrinsicContentSize()
        }
        if single { view.contentOffset = .zero }

        view.placeholder.isHidden = !text.isEmpty
        view.accessibilityLabel = placeholder

        view.onCompletionKey = onCompletionKey
        view.submit = submit
        view.onEscape = onEscape
        view.onImages = onImages

        // Only a change of the binding moves focus: a redraw before a tap's focus has reached the binding would
        // otherwise read the old false and drop the keyboard the tap just raised.
        let coordinator = context.coordinator
        guard focused != coordinator.seen else { return }
        coordinator.seen = focused
        if focused, enabled, !view.isFirstResponder {
            Task { @MainActor in if view.window != nil { view.becomeFirstResponder() } }
        } else if !focused, view.isFirstResponder {
            Task { @MainActor in view.resignFirstResponder() }
        }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, uiView view: PromptTextView, context: Context) -> CGSize? {
        let width = proposal.width.flatMap { $0.isFinite ? $0 : nil } ?? 240
        let line = max(view.lineHeight, 1)
        guard let lines else {
            let floor = line * CGFloat(minimumLines)
            let height = proposal.height.flatMap { $0.isFinite ? max($0, floor) : nil } ?? floor
            return CGSize(width: width, height: height)
        }
        let content = view.sizeThatFits(CGSize(width: width, height: .greatestFiniteMagnitude)).height
        let height = min(max(content, line * CGFloat(lines.lowerBound)), line * CGFloat(lines.upperBound))
        return CGSize(width: width, height: height.rounded(.up))
    }

    struct Style: Equatable {
        let pointSize: CGFloat
        let foreground: Color
    }

    struct Placeholder: Equatable {
        let text: String
        let pointSize: CGFloat
        let color: Color
    }

    @MainActor final class Coordinator: NSObject, UITextViewDelegate {
        var parent: PromptField
        var seen = false
        var appliedCaret: UUID?
        var updating = false

        func textViewDidChangeSelection(_ textView: UITextView) {
            guard !updating, textView.isFirstResponder else { return }
            parent.onSelection?(textView.selectedRange)
        }

        init(_ parent: PromptField) { self.parent = parent }

        func textViewDidChange(_ textView: UITextView) {
            (textView as? PromptTextView)?.placeholder.isHidden = !textView.text.isEmpty
            if parent.text != textView.text { parent.text = textView.text }
            textView.invalidateIntrinsicContentSize()
        }

        func textViewDidBeginEditing(_ textView: UITextView) {
            if !parent.focused { parent.focused = true }
        }

        func textViewDidEndEditing(_ textView: UITextView) {
            if parent.focused { parent.focused = false }
        }
    }
}

final class PromptTextView: UITextView {
    let placeholder = UILabel()
    var lineHeight: CGFloat = 20
    var style: PromptField.Style?
    var placeholderStyle: PromptField.Placeholder?
    var submit: PromptField.Submit?
    var onEscape: (() -> Void)?
    var onImages: (([(Data, UTType?)]) -> Void)?
    var onCompletionKey: ((UIKeyboardHIDUsage) -> Bool)?
    private var swallowed: Set<UIPress> = []

    init() {
        super.init(frame: .zero, textContainer: nil)
        placeholder.numberOfLines = 1
        placeholder.lineBreakMode = .byTruncatingTail
        placeholder.isAccessibilityElement = false
        addSubview(placeholder)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

    override func layoutSubviews() {
        super.layoutSubviews()
        placeholder.frame = CGRect(x: textContainerInset.left + textContainer.lineFragmentPadding, y: textContainerInset.top,
                                   width: bounds.width - textContainerInset.left - textContainerInset.right, height: lineHeight)
    }

    override var intrinsicContentSize: CGSize { CGSize(width: UIView.noIntrinsicMetric, height: UIView.noIntrinsicMetric) }

    // MARK: Keys

    override func pressesBegan(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        var rest = presses
        for press in presses {
            guard let key = press.key, handle(key) else { continue }
            swallowed.insert(press)
            rest.remove(press)
        }
        if !rest.isEmpty { super.pressesBegan(rest, with: event) }
    }

    override func pressesEnded(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        let rest = forward(presses)
        if !rest.isEmpty { super.pressesEnded(rest, with: event) }
    }

    override func pressesCancelled(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        let rest = forward(presses)
        if !rest.isEmpty { super.pressesCancelled(rest, with: event) }
    }

    private func forward(_ presses: Set<UIPress>) -> Set<UIPress> {
        let rest = presses.subtracting(swallowed)
        swallowed.subtract(presses)
        return rest
    }

    private func handle(_ key: UIKey) -> Bool {
        if markedTextRange == nil, key.modifierFlags.intersection([.shift, .alternate, .control, .command]).isEmpty,
           onCompletionKey?(key.keyCode) == true { return true }
        if key.keyCode == .keyboardEscape, let onEscape {
            onEscape()
            return true
        }
        guard key.keyCode == .keyboardReturnOrEnter || key.keyCode == .keypadEnter,
              markedTextRange == nil, let submit else { return false }
        let modifiers = key.modifierFlags.intersection([.shift, .alternate, .control, .command])
        switch submit {
        case .onReturn(let action):
            if modifiers.isEmpty || modifiers == .command {
                action()
            } else {
                insertText("\n")
            }
        case .onCommandReturn(let action):
            guard modifiers == .command else { return false }
            action()
        }
        return true
    }

    // MARK: Paste

    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool {
        if action == #selector(paste(_:)), onImages != nil, UIPasteboard.general.hasImages { return true }
        return super.canPerformAction(action, withSender: sender)
    }

    override func paste(_ sender: Any?) {
        let board = UIPasteboard.general
        guard let onImages, board.hasImages else { return super.paste(sender) }
        var images: [(Data, UTType?)] = []
        var texts: [String] = []
        for item in board.items {
            if let image = Self.image(in: item) {
                images.append(image)
            } else if let text = item[UTType.utf8PlainText.identifier] as? String ?? item[UTType.plainText.identifier] as? String {
                texts.append(text)
            }
        }
        if !texts.isEmpty { insertText(texts.joined(separator: "\n")) }
        if !images.isEmpty { onImages(images) }
    }

    private static func image(in item: [String: Any]) -> (Data, UTType?)? {
        for (identifier, value) in item {
            guard let type = UTType(identifier), type.conforms(to: .image) else { continue }
            if let data = value as? Data { return (data, type) }
            if let image = value as? UIImage, let data = image.pngData() { return (data, .png) }
        }
        return nil
    }
}
