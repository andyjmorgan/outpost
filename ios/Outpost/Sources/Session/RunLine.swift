import OutpostModel
import OutpostTransport
import SwiftUI

/// Quiet mode: a run of steps folded to one line, "Working for 1m 12s  9 steps"; tap to see the steps.
struct RunLine: View {
    let items: [SessionItem]
    let working: Bool
    let model: SessionScreenModel
    @Binding var open: Set<String>
    @Environment(\.op) private var c

    private var key: String { "run-" + (items.first?.id ?? "") }

    var body: some View {
        let expanded = open.contains(key)
        VStack(alignment: .leading, spacing: 4) {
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
                        ToolStack(items: items)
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
                .transition(.opacity)
            }
        }
    }
}

/// The icons of the steps in a run, alike ones counted together; a failed step's icon is red.
struct ToolStack: View {
    let items: [SessionItem]
    @Environment(\.op) private var c

    var body: some View {
        let groups = Self.groups(items)
        HStack(spacing: -4) {
            ForEach(groups, id: \.key) { group in
                group.icon.view(size: 11)
                    .foregroundStyle(group.failed ? c.danger : c.mutedForeground)
                    .frame(width: 18, height: 18)
                    .background(c.elevated, in: Circle())
                    .overlay(Circle().stroke(group.failed ? c.danger.opacity(0.45) : c.border, lineWidth: 1))
            }
        }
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
            OPCallout(tone: .danger) {
                Text(turn.failure?.message ?? "This turn failed.")
            }
        default:
            EmptyView()
        }
    }
}
