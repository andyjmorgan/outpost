import OutpostModel
import OutpostTransport
import SwiftUI

struct SessionPeekKey: PreferenceKey {
    struct Peek {
        let row: ActivityRow
        let bounds: Anchor<CGRect>
    }

    static var defaultValue: Peek? { nil }

    static func reduce(value: inout Peek?, nextValue: () -> Peek?) {
        value = value ?? nextValue()
    }
}

private struct SessionPeekLayer: ViewModifier {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        content.overlayPreferenceValue(SessionPeekKey.self) { peek in
            GeometryReader { proxy in
                if let peek {
                    SessionPeekPlacement(row: peek.row, anchor: proxy[peek.bounds], space: proxy.size)
                        .id(peek.row.id)
                        .transition(.asymmetric(insertion: reduceMotion ? .identity : .opacity.combined(with: .offset(y: -4)),
                                                removal: .identity))
                }
            }
            .animation(reduceMotion ? nil : OPMotion.menuIn, value: peek?.row.id)
            .allowsHitTesting(false)
            .accessibilityHidden(true)
        }
    }
}

private struct SessionPeekPlacement: View {
    let row: ActivityRow
    let anchor: CGRect
    let space: CGSize
    @State private var height: CGFloat = 0

    var body: some View {
        let x = min(anchor.maxX + 8, space.width - SessionPeekCard.width - 8)
        let y = min(max(anchor.minY - 6, 8), max(8, space.height - height - 8))
        SessionPeekCard(row: row)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = $0 }
            .offset(x: x, y: y)
    }
}

extension View {
    func sessionPeekLayer() -> some View { modifier(SessionPeekLayer()) }
}

struct SessionPeekCard: View {
    let row: ActivityRow
    @Environment(\.op) private var c

    static let width: CGFloat = 288

    private var session: Session { row.session }

    var body: some View {
        let state = SessionDisplayState(session, stale: row.stale)
        VStack(alignment: .leading, spacing: 0) {
            HStack(alignment: .top, spacing: 8) {
                OPSessionIcon(harness: Harness(session.harness.rawValue),
                              agent: session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl), iconColor: $0.iconColor) },
                              size: .sm, tinted: false, dim: state.tone == .muted, working: state.live)
                    .padding(.top, 2)
                VStack(alignment: .leading, spacing: 2) {
                    Text(row.title).opFont(.bodyMedium).foregroundStyle(c.foreground).lineLimit(2)
                    if let job = session.agent?.job, !job.isEmpty {
                        Text(job).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1)
                    }
                }
                Spacer(minLength: 0)
                Text(state.label).opFont(.badge).foregroundStyle(OutpostTone(state.tone).color(c)).fixedSize()
            }
            Rectangle().fill(c.border).frame(height: 1).padding(.vertical, 10)
            VStack(alignment: .leading, spacing: 6) {
                line(.server, row.machine)
                if let branch = session.git?.branch ?? session.preparation?.branch, !branch.isEmpty {
                    line(session.git?.worktree != nil ? .folderGit2 : .gitBranch, branch, mono: true)
                }
                if !session.cwd.isEmpty { line(.folderOpen, Self.tilde(session.cwd), mono: true) }
                let model = [session.model, session.effort].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
                if !model.isEmpty { line(.cpu, model) }
                if !session.backgroundTasks.isEmpty {
                    let n = session.backgroundTasks.count
                    line(.layers, n == 1 ? "1 background task" : "\(n) background tasks")
                }
                line(.clock, "Active \(RelativeTime.long(session.updatedAt))")
            }
        }
        .padding(12)
        .frame(width: Self.width, alignment: .leading)
        .background(c.card, in: RoundedRectangle(cornerRadius: OPRadius.md))
        .opBorder(c.border, radius: OPRadius.md)
        .shadow(color: .black.opacity(0.18), radius: 16, y: 8)
    }

    private func line(_ icon: OPIcon, _ text: String, mono: Bool = false) -> some View {
        HStack(spacing: 8) {
            icon.view(size: 14)
            Text(text).opFont(mono ? .monoSmall : .footnote).lineLimit(1).truncationMode(.middle)
        }
        .foregroundStyle(c.mutedForeground)
    }

    static func tilde(_ path: String) -> String {
        path.replacingOccurrences(of: #"^/(?:home|Users)/[^/]+(?=/|$)"#, with: "~", options: .regularExpression)
    }
}
