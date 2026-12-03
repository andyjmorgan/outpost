import SwiftUI

enum SideTab: String, CaseIterable, Identifiable {
    case details, changes, files, agents, jobs, terminal
    var id: String { rawValue }

    var name: String {
        switch self {
        case .details: "Details"
        case .changes: "Changes"
        case .files: "Files"
        case .agents: "Agents"
        case .jobs: "Background jobs"
        case .terminal: "Terminal"
        }
    }

    var icon: OPIcon {
        switch self {
        case .details: .gauge
        case .changes: .fileDiff
        case .files: .folder
        case .agents: .workflow
        case .jobs: .listTodo
        case .terminal: .squareTerminal
        }
    }
}

enum SidePaneSize {
    static let standard: Double = 360
    static let minimum: Double = 280
    static let cap: Double = 900
    static let conversation: CGFloat = 400
    static let rail: CGFloat = 48
    static let step: Double = 24

    static func fits(row: CGFloat) -> Bool { maximum(row: row) >= minimum }
    static func maximum(row: CGFloat) -> Double { min(cap, Double(row - conversation)) }
    static func clamp(_ width: Double, row: CGFloat) -> Double { min(max(width, minimum), maximum(row: row)) }
}

/// The trailing column beside the conversation at regular width; folds to a rail of tab icons.
struct SidePane<Content: View>: View {
    let tabs: [SideTab]
    var badges: [SideTab: Int] = [:]
    let tab: SideTab
    @Binding var open: Bool
    @Binding var width: Double
    let row: CGFloat
    var barHeight: CGFloat = OPSize.hitTarget
    let select: (SideTab) -> Void
    var shown: (SideTab) -> Void = { _ in }
    @ViewBuilder let content: (SideTab) -> Content
    @State private var mounted: Set<SideTab> = []
    @State private var dragFrom: Double?
    @State private var live: Double?
    @State private var hovering = false
    @Environment(\.op) private var c

    private var shownWidth: CGFloat { CGFloat(SidePaneSize.clamp(live ?? width, row: row)) }

    var body: some View {
        HStack(spacing: 0) {
            if !open { rail }
            panel
                .frame(width: shownWidth)
                .frame(width: open ? shownWidth : 0, alignment: .leading)
                .clipped()
                .opacity(open ? 1 : 0)
                .disabled(!open)
                .accessibilityHidden(!open)
        }
        .frame(maxHeight: .infinity, alignment: .top)
        .overlay(alignment: .leading) { Rectangle().fill(c.border).frame(width: 1) }
        .overlay(alignment: .leading) { if open { edge } }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Session pane")
        .onChange(of: open ? tab : nil, initial: true) { _, visible in
            guard let visible else { return }
            mounted.insert(visible)
            shown(visible)
        }
    }

    // MARK: Open

    private var panel: some View {
        VStack(spacing: 0) {
            HStack(spacing: 2) {
                ForEach(tabs) { item in tabButton(item) }
                Spacer(minLength: 4)
                iconButton(.panelRightClose, "Fold the side pane") { open = false }
            }
            .padding(.horizontal, 8)
            .frame(height: barHeight)
            .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
            ZStack {
                ForEach(tabs) { item in
                    if mounted.contains(item) {
                        VStack(spacing: 0) {
                            Text(item.name).opFont(.footnoteStrong).foregroundStyle(c.foreground)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(.horizontal, 16).padding(.vertical, 10)
                                .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
                                .accessibilityAddTraits(.isHeader)
                            content(item).frame(maxWidth: .infinity, maxHeight: .infinity)
                        }
                        .opacity(item == tab ? 1 : 0)
                        .disabled(item != tab)
                        .accessibilityHidden(item != tab)
                    }
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private func tabButton(_ item: SideTab) -> some View {
        let selected = item == tab
        let badge = badges[item].flatMap { $0 > 0 ? $0 : nil }
        return Button { select(item) } label: {
            item.icon.view(size: OPSize.iconButton)
                .foregroundStyle(selected ? c.foreground : c.mutedForeground)
                .frame(width: OPSize.controlSmall, height: OPSize.controlSmall)
                .overlay {
                    if selected { RoundedRectangle(cornerRadius: OPRadius.sm).strokeBorder(c.border, lineWidth: 1) }
                }
                .overlay(alignment: .topTrailing) { if let badge { corner(badge) } }
                .frame(height: OPSize.hitTarget)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .help(item.name)
        .accessibilityLabel(item.name)
        .accessibilityValue(badge.map(String.init) ?? "")
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private func corner(_ count: Int) -> some View {
        Text("\(count)").font(.custom("IBMPlexMono-Medm", fixedSize: 9)).monospacedDigit()
            .foregroundStyle(c.mutedForeground)
            .padding(.horizontal, 2)
            .frame(minWidth: 14, minHeight: 14)
            .background(c.background, in: Capsule())
            .overlay(Capsule().strokeBorder(c.border, lineWidth: 1))
            .offset(x: 5, y: 1)
            .accessibilityHidden(true)
    }

    private func iconButton(_ icon: OPIcon, _ label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            icon.view(size: OPSize.iconButton).foregroundStyle(c.mutedForeground)
                .frame(width: OPSize.controlSmall, height: OPSize.controlSmall)
                .opHitTarget()
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .help(label)
        .accessibilityLabel(label)
    }

    // MARK: Rail

    private var rail: some View {
        VStack(spacing: 4) {
            iconButton(.panelRightOpen, "Open the side pane") { open = true }
            Rectangle().fill(c.border).frame(width: 24, height: 1).padding(.vertical, 4)
            ForEach(tabs) { item in
                let badge = badges[item].flatMap { $0 > 0 ? $0 : nil }
                Button { select(item) } label: {
                    item.icon.view(size: OPSize.iconButton).foregroundStyle(c.mutedForeground)
                        .frame(width: OPSize.controlSmall, height: OPSize.controlSmall)
                        .overlay(alignment: .topTrailing) { if let badge { corner(badge) } }
                        .opHitTarget()
                }
                .buttonStyle(.plain)
                .hoverEffect(.highlight)
                .help(item.name)
                .accessibilityLabel(item.name)
                .accessibilityValue(badge.map(String.init) ?? "")
            }
        }
        .padding(.top, 8)
        .frame(width: SidePaneSize.rail)
        .frame(maxHeight: .infinity, alignment: .top)
    }

    // MARK: Resize

    private var edge: some View {
        Rectangle().fill(hovering || dragFrom != nil ? c.borderStrong : .clear).frame(width: 1)
            .frame(width: 20)
            .contentShape(Rectangle())
            .offset(x: -10)
            .onHover { hovering = $0 }
            .gesture(
                DragGesture(minimumDistance: 2, coordinateSpace: .global)
                    .onChanged { drag in
                        let from = dragFrom ?? SidePaneSize.clamp(width, row: row)
                        dragFrom = from
                        live = SidePaneSize.clamp(from - Double(drag.translation.width), row: row)
                    }
                    .onEnded { _ in
                        if let live { width = live }
                        live = nil
                        dragFrom = nil
                    }
            )
            .onTapGesture(count: 2) { width = SidePaneSize.standard }
            .accessibilityElement()
            .accessibilityLabel("Resize the side pane")
            .accessibilityValue("\(Int(shownWidth)) points")
            .accessibilityAdjustableAction { direction in
                let now = SidePaneSize.clamp(width, row: row)
                switch direction {
                case .increment: width = SidePaneSize.clamp(now + SidePaneSize.step, row: row)
                case .decrement: width = SidePaneSize.clamp(now - SidePaneSize.step, row: row)
                @unknown default: break
                }
            }
    }
}
