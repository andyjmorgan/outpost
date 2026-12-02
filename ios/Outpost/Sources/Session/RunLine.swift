import OutpostModel
import OutpostTransport
import OutpostWire
import SwiftUI

/// Quiet mode: a run of steps folded to one line, "Working for 1m 12s  9 steps"; tap to see the steps.
struct RunLine: View {
    let items: [SessionItem]
    let working: Bool
    var turnRunning = false
    let model: SessionScreenModel
    @Binding var open: Set<String>
    @Environment(\.op) private var c

    private var key: String { "run-" + (items.first?.id ?? "") }
    private var live: Bool { working || items.contains { $0.status == "running" } }

    var body: some View {
        let expanded = open.contains(key)
        VStack(alignment: .leading, spacing: 0) {
            TimelineView(.periodic(from: .now, by: 1)) { context in
                let summary = RunSummary(items, working: working, now: context.date)
                Button {
                    withAnimation(.easeInOut(duration: 0.2)) {
                        if expanded { open.remove(key) } else { open.insert(key) }
                    }
                } label: {
                    HStack(spacing: 8) {
                        VStack(alignment: .leading, spacing: 0) {
                            HStack(spacing: 8) {
                                LiveDot(live: summary.live)
                                Text(summary.title).fontWeight(.medium).monospacedDigit()
                                    .foregroundStyle(summary.live ? c.foreground : c.mutedForeground)
                                Text(summary.steps).foregroundStyle(c.mutedForeground).lineLimit(1)
                            }
                            .frame(minHeight: 18)
                            if model.workPhrases {
                                WorkPhrase(live: live, turnId: items.first?.turnId ?? "", turnRunning: turnRunning)
                            } else if live, let latest = StepText.latest(items) {
                                Text(latest).opFont(.monoMicro).foregroundStyle(c.faintForeground)
                                    .lineLimit(1).truncationMode(.tail)
                                    .padding(.leading, 22)
                            }
                        }
                        Spacer(minLength: 0)
                        ToolStack(items: items, animated: summary.live, serverIcons: ToolIcons.serverIcons(model.view.state.items),
                                  limit: 5, chip: 28)
                        OPIcon.chevronRight.view(size: 12).foregroundStyle(c.faintForeground)
                            .rotationEffect(.degrees(expanded ? 90 : 0))
                    }
                    .opFont(.footnote)
                    .padding(.vertical, 4)
                    .padding(.horizontal, 6)
                    .frame(minHeight: 26)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .padding(.horizontal, -6)
                .accessibilityLabel([summary.title, summary.steps, summary.failed > 0 ? "\(summary.failed) failed" : nil]
                    .compactMap { $0 }.joined(separator: ", "))
                .accessibilityValue(expanded ? "expanded" : "collapsed")
            }
            if expanded {
                VStack(alignment: .leading, spacing: 1) {
                    ForEach(items, id: \.id) { CanvasItemView(item: $0, model: model, open: $open) }
                }
                .padding(.leading, 12)
                .overlay(alignment: .leading) { Rectangle().fill(c.border).frame(width: 1) }
                .padding(.leading, 5)
                .padding(.top, 4)
                .transition(.opacity)
            }
        }
    }
}

/// Beside the run's title: accent and breathing while it works, faint once it ends.
private struct LiveDot: View {
    let live: Bool
    @State private var dim = false
    @Environment(\.op) private var c
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        Circle().fill(live ? c.accent : c.faintForeground).frame(width: 4, height: 4)
            .opacity(live && dim ? 0.35 : 1)
            .padding(.horizontal, 5)
            .task(id: live && !reduceMotion) {
                dim = false
                guard live, !reduceMotion else { return }
                withAnimation(.easeInOut(duration: 0.9).repeatForever(autoreverses: true)) { dim = true }
            }
    }
}

/// The run's most used tools as overlapping chips, most used in front. They move as the run goes:
/// a newcomer flies in, a change of rank slides them, another call hops a chip, a failure shakes it red.
struct ToolStack: View {
    let items: [SessionItem]
    var animated = true
    var serverIcons: [String: String]?
    var limit = 3
    var chip: CGFloat = 18
    @Environment(\.op) private var c
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let groups = Self.groups(items, serverIcons: serverIcons ?? ToolIcons.serverIcons(items), limit: limit)
        let step = (chip * 0.61).rounded()
        let moving = animated && !reduceMotion
        ZStack(alignment: .trailing) {
            ForEach(Array(groups.enumerated()), id: \.element.key) { rank, group in
                ToolChip(group: group, moving: moving, size: chip)
                    .offset(x: -CGFloat(groups.count - 1 - rank) * step)
                    .zIndex(Double(10 - rank))
                    .transition(moving ? .modifier(active: FlyIn(progress: 0), identity: FlyIn(progress: 1)) : .identity)
            }
        }
        .frame(width: groups.isEmpty ? 0 : chip + CGFloat(groups.count - 1) * step, height: chip, alignment: .trailing)
        .animation(moving ? .easeOut(duration: 0.42) : nil, value: groups.map(\.key))
        .accessibilityHidden(true)
    }

    struct Group { var key: String; var icon: StepGlyph; var failed: Bool; var count: Int }

    static func groups(_ items: [SessionItem], serverIcons: [String: String], limit: Int = 3) -> [Group] {
        rankTools(items, limit: limit) { ToolIcons.key($0, serverIcons: serverIcons) }.map { tool in
            let icon = ToolIcons.picture(tool.item, serverIcons: serverIcons).map(StepGlyph.picture) ?? StepGlyph.of(key: tool.key)
            return Group(key: tool.key, icon: icon, failed: tool.failed, count: tool.count)
        }
    }
}

struct TurnNote: View {
    let turn: SessionTurn
    @Environment(\.op) private var c

    var body: some View {
        switch turn.status {
        case "interrupted":
            Text("You stopped this turn.").opFont(.footnote).foregroundStyle(c.faintForeground)
        case "queued":
            Text("Queued. It starts when the current turn ends.").opFont(.footnote).foregroundStyle(c.faintForeground)
                .frame(maxWidth: .infinity, alignment: .trailing)
        case "failed":
            FailureNote(failure: turn.failure ?? SessionFailure(class: "unknown", message: ""))
        default:
            EmptyView()
        }
    }
}

struct FailureNote: View {
    let failure: SessionFailure
    @Environment(\.op) private var c

    private var title: String {
        switch failure.class {
        case "usage_limit": "You have reached your usage limit"
        case "provider": "The provider returned an error"
        case "transport": "The connection to the provider failed"
        case "permission": "Not permitted"
        default: "The turn failed"
        }
    }

    private var reset: String? {
        guard let at = failure.resetAt, let date = ISO8601DateFormatter.flexible(at) else { return nil }
        return "Resets " + date.formatted(.dateTime.weekday(.abbreviated).hour().minute()) + "."
    }

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            OPIcon.alertTriangle.view(size: 13).foregroundStyle(c.danger)
            VStack(alignment: .leading, spacing: 2) {
                Text(title).opFont(.footnoteStrong).foregroundStyle(c.foreground)
                if !failure.message.isEmpty {
                    Text(failure.message).opFont(.caption).foregroundStyle(c.mutedForeground).textSelection(.enabled)
                }
                if let reset { Text(reset).opFont(.caption).foregroundStyle(c.mutedForeground) }
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
        .overlay(alignment: .leading) { Rectangle().fill(c.danger).frame(width: 2) }
        .opBorder(c.border, radius: OPRadius.md)
        .accessibilityElement(children: .combine)
    }
}

private extension ISO8601DateFormatter {
    static func flexible(_ text: String) -> Date? {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = f.date(from: text) { return d }
        f.formatOptions = [.withInternetDateTime]
        return f.date(from: text)
    }
}

private struct ToolChip: View {
    let group: ToolStack.Group
    let moving: Bool
    var size: CGFloat = 18
    @Environment(\.op) private var c

    var body: some View {
        StepGlyphView(glyph: group.icon, size: (size * 0.56).rounded(), tint: group.failed && group.icon.tints ? c.danger : c.faintForeground)
            .frame(width: size, height: size)
            .background(group.failed ? c.danger.opacity(0.1) : c.card, in: Circle())
            .overlay(Circle().strokeBorder(group.failed ? c.danger.opacity(0.45) : c.border, lineWidth: 1))
            .background(Circle().fill(c.background).padding(-2))
            .animation(moving ? .easeOut(duration: 0.2) : nil, value: group.failed)
            .keyframeAnimator(initialValue: Motion(), trigger: moving ? group.count : 0) { chip, m in
                chip.offset(y: m.y).scaleEffect(x: m.sx, y: m.sy, anchor: .bottom)
            } keyframes: { _ in
                KeyframeTrack(\.y) {
                    CubicKeyframe(-5, duration: 0.12)
                    CubicKeyframe(0, duration: 0.09)
                    CubicKeyframe(-1, duration: 0.07)
                    CubicKeyframe(0, duration: 0.06)
                }
                KeyframeTrack(\.sx) {
                    CubicKeyframe(0.95, duration: 0.12)
                    CubicKeyframe(1.08, duration: 0.09)
                    CubicKeyframe(0.98, duration: 0.07)
                    CubicKeyframe(1, duration: 0.06)
                }
                KeyframeTrack(\.sy) {
                    CubicKeyframe(1.06, duration: 0.12)
                    CubicKeyframe(0.92, duration: 0.09)
                    CubicKeyframe(1.02, duration: 0.07)
                    CubicKeyframe(1, duration: 0.06)
                }
            }
            .keyframeAnimator(initialValue: 0.0, trigger: moving && group.failed) { chip, x in
                chip.offset(x: x)
            } keyframes: { _ in
                KeyframeTrack {
                    CubicKeyframe(-3, duration: 0.06)
                    CubicKeyframe(3, duration: 0.08)
                    CubicKeyframe(-2, duration: 0.08)
                    CubicKeyframe(2, duration: 0.08)
                    CubicKeyframe(0, duration: 0.1)
                }
            }
    }

    struct Motion { var y = 0.0; var sx = 1.0; var sy = 1.0 }
}

private struct FlyIn: ViewModifier {
    var progress: Double

    func body(content: Content) -> some View {
        content
            .offset(x: 22 * (1 - progress))
            .scaleEffect(0.8 + 0.2 * progress)
            .opacity(0.25 + 0.75 * progress)
    }
}
