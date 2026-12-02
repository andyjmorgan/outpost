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
                        if summary.live {
                            StateWord(status: "running").foregroundStyle(c.accent)
                        } else {
                            Circle().fill(c.faintForeground).frame(width: 4, height: 4).padding(.horizontal, 5)
                        }
                        Text(summary.title).fontWeight(.medium).monospacedDigit()
                            .foregroundStyle(summary.live ? c.foreground : c.mutedForeground)
                        Text(summary.steps).foregroundStyle(c.mutedForeground).lineLimit(1)
                        Spacer(minLength: 0)
                        ToolStack(items: items, animated: summary.live)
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
            if model.workPhrases {
                WorkPhrase(live: working || items.contains { $0.status == "running" },
                           turnId: items.first?.turnId ?? "", turnRunning: turnRunning)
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

/// The run's three most used tools as overlapping chips, most used in front. They move as the run goes:
/// a newcomer flies in, a change of rank slides them, another call hops a chip, a failure shakes it red.
struct ToolStack: View {
    let items: [SessionItem]
    var animated = true
    @Environment(\.op) private var c
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        let groups = Self.groups(items)
        let moving = animated && !reduceMotion
        ZStack(alignment: .trailing) {
            ForEach(Array(groups.enumerated()), id: \.element.key) { rank, group in
                ToolChip(group: group, moving: moving)
                    .offset(x: -CGFloat(groups.count - 1 - rank) * 11)
                    .zIndex(Double(10 - rank))
                    .transition(moving ? .modifier(active: FlyIn(progress: 0), identity: FlyIn(progress: 1)) : .identity)
            }
        }
        .frame(width: groups.isEmpty ? 0 : 18 + CGFloat(groups.count - 1) * 11, height: 18, alignment: .trailing)
        .animation(moving ? .easeOut(duration: 0.42) : nil, value: groups.map(\.key))
        .accessibilityHidden(true)
    }

    struct Group { var key: String; var icon: OPIcon; var failed: Bool; var count: Int; var first: Int }

    /// Most used first, ties to the one used first; three at most.
    static func groups(_ items: [SessionItem]) -> [Group] {
        var seen: [String: Int] = [:]
        var out: [Group] = []
        for (n, item) in items.enumerated() where item.type != "request" && item.type != "reasoning" && item.type != "plan" {
            let (key, icon): (String, OPIcon) = switch item.type {
            case "file_change": ("file", .filePen)
            case "web_search": ("web", .globe)
            case "tool": ("tool:" + (item.body["name"]?.stringValue ?? ""), .wrench)
            default: ("command", .squareTerminal)
            }
            if let i = seen[key] {
                out[i].count += 1
                if item.status == "failed" { out[i].failed = true }
            } else {
                seen[key] = out.count
                out.append(Group(key: key, icon: icon, failed: item.status == "failed", count: 1, first: n))
            }
        }
        return Array(out.sorted { $0.count != $1.count ? $0.count > $1.count : $0.first < $1.first }.prefix(3))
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
    @Environment(\.op) private var c

    var body: some View {
        group.icon.view(size: 11)
            .foregroundStyle(group.failed ? c.danger : c.mutedForeground)
            .frame(width: 18, height: 18)
            .background(c.elevated, in: Circle())
            .overlay(Circle().stroke(group.failed ? c.danger.opacity(0.45) : c.border, lineWidth: 1))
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
