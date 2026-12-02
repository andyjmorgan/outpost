import OutpostTransport
import SwiftUI

struct OPToast: Identifiable, Equatable {
    enum Kind: Equatable { case plain, success, error, loading, needsYou }

    /// The same id replaces in place, as connection toasts do.
    let id: String
    var kind: Kind
    var title: String
    var description: String?
    var trailing: String?
    var actionLabel: String?
    var action: (@MainActor () -> Void)?
    /// nil = until replaced or dismissed.
    var duration: Duration? = .seconds(4)
    /// The connection layout: title and trailing text in one row, title truncated.
    var oneLine = false

    static func == (a: OPToast, b: OPToast) -> Bool {
        a.id == b.id && a.kind == b.kind && a.title == b.title && a.description == b.description
            && a.trailing == b.trailing && a.actionLabel == b.actionLabel && a.duration == b.duration && a.oneLine == b.oneLine
    }
}

@MainActor @Observable
final class ToastCenter {
    private(set) var toasts: [OPToast] = []
    @ObservationIgnored private var timers: [String: Task<Void, Never>] = [:]

    func show(_ toast: OPToast) {
        timers[toast.id]?.cancel()
        if let index = toasts.firstIndex(where: { $0.id == toast.id }) {
            toasts[index] = toast
        } else {
            toasts.insert(toast, at: 0)
        }
        UIAccessibility.post(notification: .announcement, argument: [toast.title, toast.trailing, toast.description]
            .compactMap { $0 }.joined(separator: ". "))
        if let duration = toast.duration {
            timers[toast.id] = Task { [weak self] in
                try? await Task.sleep(for: duration)
                guard !Task.isCancelled else { return }
                self?.dismiss(toast.id)
            }
        }
    }

    func dismiss(_ id: String) {
        timers.removeValue(forKey: id)?.cancel()
        toasts.removeAll { $0.id == id }
    }

    /// The transport's toasts, in the connection layout.
    func apply(_ event: ToastEvent, retry: @escaping @MainActor (String) -> Void) {
        switch event {
        case .dismiss(let id):
            dismiss(id)
        case .show(let t):
            var toast = OPToast(id: t.id, kind: .plain, title: t.title, trailing: t.trailing, duration: t.duration, oneLine: true)
            toast.kind = switch t.kind {
            case .loading: .loading
            case .success: .success
            case .error: .error
            }
            if case .retry(let hostId)? = t.action {
                toast.actionLabel = "Retry"
                toast.action = { retry(hostId) }
            }
            show(toast)
        }
    }
}

/// Top of the window, above sheets: newest first, at most three, 8 apart.
struct OPToastOverlay: View {
    let center: ToastCenter
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(spacing: 8) {
            ForEach(center.toasts.prefix(3)) { toast in
                OPToastView(toast: toast) { center.dismiss(toast.id) }
                    .transition(reduceMotion ? .opacity : .move(edge: .top).combined(with: .opacity))
            }
        }
        .frame(maxWidth: regular ? 356 : .infinity)
        .padding(.horizontal, regular ? 0 : OPSpace.gutter)
        .padding(.top, 8)
        .animation(.easeOut(duration: 0.3), value: center.toasts)
    }
}

struct OPToastView: View {
    let toast: OPToast
    let dismiss: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        HStack(alignment: toast.oneLine ? .center : .top, spacing: 10) {
            icon.frame(width: 16, height: 16)
            if toast.oneLine {
                Text(toast.title).opFont(.calloutMedium).foregroundStyle(c.foreground).lineLimit(1).truncationMode(.tail)
                Spacer(minLength: 4)
                if let trailing = toast.trailing {
                    Text(trailing).opFont(.footnote).monospacedDigit().foregroundStyle(c.mutedForeground).fixedSize()
                }
            } else {
                VStack(alignment: .leading, spacing: 2) {
                    Text(toast.title).opFont(.calloutMedium).foregroundStyle(c.foreground)
                    if let description = toast.description {
                        Text(description).opFont(.callout).foregroundStyle(c.mutedForeground)
                    }
                }
                Spacer(minLength: 4)
            }
            if let label = toast.actionLabel, let action = toast.action {
                Button(label) {
                    dismiss()
                    action()
                }
                .opStyle(.secondary, size: .small)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.md))
        .opBorder(c.border, radius: OPRadius.md)
        .opShadow(.xxl)
        .gesture(DragGesture(minimumDistance: 10).onEnded { if $0.translation.height < -10 { dismiss() } })
        .accessibilityElement(children: .combine)
        .accessibilityAction(named: "Dismiss", dismiss)
    }

    @ViewBuilder private var icon: some View {
        switch toast.kind {
        case .plain: EmptyView()
        case .success: OPIcon.circleCheck.view(size: 16).foregroundStyle(c.success)
        case .error: OPIcon.circleAlert.view(size: 16).foregroundStyle(c.danger)
        case .loading: ProgressView().controlSize(.mini).tint(c.mutedForeground)
        case .needsYou: Circle().fill(c.warning).frame(width: 8, height: 8).pulsing()
        }
    }
}
