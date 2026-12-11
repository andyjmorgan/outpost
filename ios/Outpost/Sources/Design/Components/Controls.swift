import SwiftUI

// MARK: - Focus ring

/// The Outpost keyboard-focus ring: 2 pt foreground, 2 pt outside the control. Shows for keyboard focus only.
struct OPFocusRing<S: InsettableShape>: ViewModifier {
    @Environment(\.isFocused) private var focused
    @Environment(\.op) private var c
    let shape: S

    func body(content: Content) -> some View {
        content
            .focusEffectDisabled()
            .overlay(shape.inset(by: -3).stroke(c.foreground, lineWidth: 2).opacity(focused ? 1 : 0))
            .animation(OPMotion.fast, value: focused)
    }
}

// MARK: - Button

/// `accentOutline` and `dangerOutline` carry their colour in the text and the outline, never a fill (owner's call).
enum OPButtonVariant { case primary, secondary, outline, ghost, danger, link, accentOutline, dangerOutline }

enum OPButtonSize {
    case regular, small, large, icon, iconSmall

    var height: CGFloat {
        switch self {
        case .regular, .icon: 32
        case .small, .iconSmall: 28
        case .large: 36
        }
    }

    var hPad: CGFloat {
        switch self {
        case .regular: 12
        case .small: 10
        case .large: 16
        case .icon, .iconSmall: 0
        }
    }

    var font: OPFont { self == .small || self == .iconSmall ? .footnoteMedium : .calloutMedium }
}

/// The web's button. Pressed uses the web's hover step: the web has no pressed state and touch has no hover.
struct OPButtonStyle: ButtonStyle {
    var variant: OPButtonVariant = .secondary
    var size: OPButtonSize = .regular

    func makeBody(configuration: Configuration) -> some View {
        Styled(configuration: configuration, variant: variant, size: size)
    }

    private struct Styled: View {
        let configuration: Configuration
        let variant: OPButtonVariant
        let size: OPButtonSize
        @Environment(\.op) private var c
        @Environment(\.isEnabled) private var enabled
        @State private var hovering = false
        @ScaledMetric(relativeTo: .callout) private var scale: CGFloat = 1

        var body: some View {
            let active = configuration.isPressed || hovering
            let square = size == .icon || size == .iconSmall
            let shape = RoundedRectangle(cornerRadius: variant == .link ? 0 : OPRadius.md, style: .circular)
            let height = size.height * max(1, scale)
            configuration.label
                .opFont(size.font)
                .labelStyle(OPButtonLabelStyle())
                .lineLimit(1)
                .foregroundStyle(foreground(active))
                .underline(variant == .link, color: c.accent)
                .padding(.horizontal, variant == .link ? 0 : size.hPad)
                .frame(width: square ? height : nil)
                .frame(minHeight: variant == .link ? nil : height)
                .background(background(active), in: shape)
                .overlay {
                    switch variant {
                    case .secondary, .outline: shape.strokeBorder(c.border, lineWidth: 1)
                    case .danger: shape.strokeBorder(c.danger.opacity(0.20), lineWidth: 1)
                    case .accentOutline: shape.strokeBorder(c.accent.opacity(0.55), lineWidth: 1)
                    case .dangerOutline: shape.strokeBorder(c.danger.opacity(0.45), lineWidth: 1)
                    default: EmptyView()
                    }
                }
                .opacity(enabled ? 1 : 0.5)
                .contentShape(Rectangle().inset(by: -max(0, (OPSize.hitTarget - height) / 2)))
                .onHover { hovering = $0 }
                .animation(OPMotion.fast, value: active)
                .modifier(OPFocusRing(shape: shape))
        }

        private func background(_ active: Bool) -> Color {
            switch variant {
            case .primary: active ? c.accentStrong : c.accent
            case .secondary: active ? c.elevated : c.card
            case .outline, .ghost: active ? c.elevated : .clear
            case .danger: c.danger.opacity(active ? 0.20 : 0.10)
            case .link: .clear
            case .accentOutline: active ? c.accent.opacity(0.12) : .clear
            case .dangerOutline: active ? c.danger.opacity(0.12) : .clear
            }
        }

        private func foreground(_ active: Bool) -> Color {
            switch variant {
            case .primary: c.onAccent
            case .secondary, .outline: c.foreground
            case .ghost: active ? c.foreground : c.mutedForeground
            case .danger, .dangerOutline: c.danger
            case .link: active ? c.accent : c.foreground
            case .accentOutline: c.accent
            }
        }
    }
}

/// 14 pt icon, 8 pt gap.
struct OPButtonLabelStyle: LabelStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(spacing: 8) {
            configuration.icon.frame(width: OPSize.iconButton, height: OPSize.iconButton)
            configuration.title
        }
    }
}

extension Button {
    func opStyle(_ variant: OPButtonVariant = .secondary, size: OPButtonSize = .regular) -> some View {
        buttonStyle(OPButtonStyle(variant: variant, size: size))
    }
}

// MARK: - Badge

struct OPBadge: View {
    enum Variant: CaseIterable { case muted, outline, accent, success, warning, danger, info, plum }

    let text: String
    var variant: Variant = .muted
    var icon: OPIcon?
    @Environment(\.op) private var c

    var body: some View {
        let (fg, bg) = colors
        HStack(spacing: 4) {
            icon?.view(size: OPSize.iconSmall)
            Text(text).lineLimit(1)
        }
        .opFont(.badge)
        .foregroundStyle(fg)
        .padding(.horizontal, 8)
        .padding(.vertical, 2)
        .background(bg, in: RoundedRectangle(cornerRadius: OPRadius.sm))
        .opBorder(variant == .muted || variant == .outline ? c.border : fg.opacity(0.20), radius: OPRadius.sm)
    }

    private var colors: (Color, Color) {
        switch variant {
        case .muted: (c.mutedForeground, c.elevated)
        case .outline: (c.foreground, .clear)
        case .accent: (c.accent, c.accent.opacity(0.10))
        case .success: (c.success, c.success.opacity(0.10))
        case .warning: (c.warning, c.warning.opacity(0.10))
        case .danger: (c.danger, c.danger.opacity(0.10))
        case .info: (c.info, c.info.opacity(0.10))
        case .plum: (c.plum, c.plum.opacity(0.10))
        }
    }
}

// MARK: - StatusPill

/// A 6 pt dot and a label. VoiceOver reads the label; the tone is never announced as a colour.
struct OPStatusPill: View {
    let tone: OutpostTone
    let label: String
    var live = false
    var medium = false
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 6) {
            Circle().frame(width: OPSize.dot, height: OPSize.dot).pulsing(live)
            Text(label).opFont(medium ? .footnoteMedium : .footnoteStrong).lineLimit(1).fixedSize()
        }
        .foregroundStyle(tone.color(c))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(label)
    }
}

// MARK: - IconTile

struct OPIconTile: View {
    let icon: OPIcon
    var tone: OutpostTone = .accent
    @Environment(\.op) private var c
    @ScaledMetric(relativeTo: .body) private var side: CGFloat = 36

    var body: some View {
        icon.view(size: side * 16 / 36)
            .foregroundStyle(tone.color(c))
            .frame(width: side, height: side)
            .background(tone.fill(c), in: RoundedRectangle(cornerRadius: OPRadius.lg))
            .accessibilityHidden(true)
    }
}

// MARK: - Callout

struct OPCallout<Content: View>: View {
    enum Tone { case info, warning, danger }

    var tone: Tone = .info
    @ViewBuilder var content: Content
    @Environment(\.op) private var c

    var body: some View {
        let (icon, color, prefix): (OPIcon, Color, String?) = switch tone {
        case .info: (.info, c.info, nil)
        case .warning: (.alertTriangle, c.warning, "Warning:")
        case .danger: (.shieldAlert, c.danger, "Error:")
        }
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            // VoiceOver hears "Warning:" or "Error:" first: the icon carries it (iOS-only; the web relies on the icon).
            icon.view(size: OPSize.icon).foregroundStyle(color)
                .accessibilityHidden(prefix == nil)
                .accessibilityLabel(prefix ?? "")
            content
            .opFont(.body)
            .lineSpacing(4)
            .foregroundStyle(c.foreground)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(12)
        .background(color.opacity(0.05), in: RoundedRectangle(cornerRadius: OPRadius.lg))
        .opBorder(color.opacity(0.20), radius: OPRadius.lg)
        .accessibilityElement(children: .combine)
    }
}

// MARK: - Inputs

/// The web's input: elevated fill, hairline that turns accent with a 3 pt halo while editing.
/// A modifier rather than a TextFieldStyle, whose configuration isn't main-actor isolated.
struct OPField: ViewModifier {
    var mono = false
    @Environment(\.op) private var c
    @Environment(\.isEnabled) private var enabled
    @FocusState private var focused: Bool
    @ScaledMetric(relativeTo: .callout) private var height: CGFloat = 32

    func body(content: Content) -> some View {
        content
            .textFieldStyle(.plain)
            .focused($focused)
            .opFont(mono ? .mono : .callout)
            .foregroundStyle(c.foreground)
            .tint(c.accent)
            .padding(.horizontal, 10)
            .frame(minHeight: height)
            .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.md))
            .opBorder(focused ? c.accent : c.border, radius: OPRadius.md)
            .overlay(RoundedRectangle(cornerRadius: OPRadius.md + 3).inset(by: -3)
                .stroke(c.accent.opacity(0.15), lineWidth: 3).opacity(focused ? 1 : 0))
            .opacity(enabled ? 1 : 0.5)
            .frame(minHeight: OPSize.hitTarget)
            .contentShape(Rectangle())
            .onTapGesture { focused = true }
            .animation(OPMotion.fast, value: focused)
    }
}

extension View {
    func opField(mono: Bool = false) -> some View { modifier(OPField(mono: mono)) }
}

struct OPFormField<Control: View>: View {
    let label: String
    var required = false
    var hint: String?
    @ViewBuilder var control: Control
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 2) {
                Text(label)
                if required { Text("*").foregroundStyle(c.danger) }
            }
            .opFont(.footnoteMedium)
            .foregroundStyle(c.mutedForeground)
            .accessibilityHidden(true)
            control
                .accessibilityLabel(required ? "\(label), required" : label)
                .accessibilityHint(hint ?? "")
            if let hint {
                Text(hint).opFont(.footnote).lineSpacing(4).foregroundStyle(c.faintForeground).accessibilityHidden(true)
            }
        }
    }
}

/// Section title in the web's case: not uppercased like a Form header.
struct OPFormSection<Content: View>: View {
    let title: String
    @ViewBuilder var content: Content
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title).opFont(.footnoteMedium).foregroundStyle(c.mutedForeground).accessibilityAddTraits(.isHeader)
            content
        }
    }
}

/// A sheet's close control: a muted x, never a word.
struct OPCloseButton: View {
    var action: (@MainActor () -> Void)?
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    var body: some View {
        Button { if let action { action() } else { dismiss() } } label: { OPIcon.x.view(size: 14).foregroundStyle(c.mutedForeground) }
            .accessibilityLabel("Close")
            .keyboardShortcut(.cancelAction)
    }
}
