import OutpostWire
import SwiftUI

/// The navigation's usage block: a meter per limit for each account; tap for the full sheet.
/// The rail's usage: one wheel per account, its limits as concentric rings with the first outermost, over the harness mark.
struct UsageRailItem: View {
    let accounts: [UsageStore.Account]
    let open: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        Button(action: open) {
            VStack(spacing: 8) {
                ForEach(accounts) { account in
                    VStack(spacing: 4) {
                        UsageWheel(account: account, side: 24)
                        UsageHarnessTile(harness: account.harness, size: .sm).scaleEffect(0.67).frame(width: 16, height: 16)
                    }
                }
            }
            .padding(.vertical, 4)
            .frame(maxWidth: .infinity)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Usage")
        .accessibilityValue(accounts.map { a in
            a.harness.displayName + ", " + a.usage.limits.map { "\($0.label) \(Int(UsageText.percent($0.usedPercent).rounded()))%" }
                .joined(separator: ", ")
        }.joined(separator: "; "))
        .accessibilityAddTraits(.isButton)
    }
}

struct UsageNavItem: View {
    let accounts: [UsageStore.Account]
    let open: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        if accounts.count > 2 { wheels } else { bars }
    }

    /// From three subscriptions the bars give way to one centered row of marks and wheels; past four, the last shows the rest.
    private var wheels: some View {
        let shown = accounts.count > 4 ? Array(accounts.prefix(3)) : accounts
        return HStack(spacing: 8) {
            ForEach(shown) { account in
                Button(action: open) {
                    HStack(spacing: 4) {
                        Image(account.harness.mark).resizable().scaledToFit().frame(width: 18, height: 18)
                        UsageWheel(account: account, side: 26)
                    }
                    .frame(minWidth: OPSize.hitTarget, minHeight: OPSize.hitTarget)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .hoverEffect(.highlight)
                .accessibilityLabel("\(account.harness.displayName) usage")
                .accessibilityValue(UsageText.summary(account).map { "\($0.label) \(Int(UsageText.percent($0.usedPercent).rounded()))%" }
                    .joined(separator: ", "))
            }
            if shown.count < accounts.count {
                Button(action: open) {
                    Text("+\(accounts.count - shown.count)").opFont(.footnoteMedium).monospacedDigit().foregroundStyle(c.mutedForeground)
                        .frame(width: OPSize.hitTarget, height: OPSize.hitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Show all \(accounts.count) subscriptions")
            }
        }
        .frame(maxWidth: .infinity)
    }

    private var bars: some View {
        Button(action: open) {
            VStack(spacing: 10) {
                ForEach(accounts) { account in
                    HStack(alignment: .top, spacing: 10) {
                        UsageHarnessTile(harness: account.harness, size: .sm)
                        VStack(spacing: 6) {
                            ForEach(UsageText.summary(account), id: \.id) { limit in
                                let p = UsageText.percent(limit.usedPercent)
                                VStack(spacing: 2) {
                                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                                        Text(limit.label).opFont(.caption2).foregroundStyle(c.mutedForeground).lineLimit(1)
                                        Spacer(minLength: 0)
                                        Text("\(Int(p.rounded()))%").opFont(.monoSmall).monospacedDigit().foregroundStyle(c.foreground)
                                    }
                                    UsageBar(used: limit.usedPercent, height: 3)
                                }
                            }
                        }
                    }
                }
            }
            .padding(.horizontal, 4)
            .padding(.vertical, 4)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .hoverEffect(.highlight)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Usage")
        .accessibilityValue(accounts.map { a in
            a.harness.displayName + ", " + a.usage.limits.map { "\($0.label) \(Int(UsageText.percent($0.usedPercent).rounded()))%" }
                .joined(separator: ", ")
        }.joined(separator: "; "))
        .accessibilityAddTraits(.isButton)
    }
}

/// Every limit in full; what matters most here is when each one resets.
struct UsageDetail: View {
    let accounts: [UsageStore.Account]
    let now: Date
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 20) {
            ForEach(accounts) { account in
                VStack(alignment: .leading, spacing: 10) {
                    HStack(spacing: 10) {
                        UsageHarnessTile(harness: account.harness, size: .xs)
                        Text(account.harness.displayName).opFont(.bodyStrong).foregroundStyle(c.foreground).lineLimit(1)
                        Spacer(minLength: 8)
                        Text(subtitle(account)).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1)
                    }
                    VStack(spacing: 12) {
                        ForEach(account.usage.limits, id: \.id) { limit in row(limit) }
                    }
                }
                .accessibilityElement(children: .contain)
                .accessibilityLabel("\(account.harness.displayName) usage")
            }
        }
    }

    private func row(_ limit: CatalogLimit) -> some View {
        let p = UsageText.percent(limit.usedPercent)
        let reset = UsageText.resetsIn(limit.resetsAt, now: now)
        return VStack(spacing: 4) {
            HStack(alignment: .firstTextBaseline, spacing: 12) {
                Text(UsageText.label(limit)).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1)
                Spacer(minLength: 0)
                Text("\(Int(p.rounded()))%").opFont(.mono).monospacedDigit().foregroundStyle(c.foreground)
            }
            UsageBar(used: limit.usedPercent, height: 4)
            if !reset.isEmpty {
                HStack(alignment: .firstTextBaseline, spacing: 12) {
                    Text(reset.prefix(1).uppercased() + reset.dropFirst()).opFont(.callout).fontWeight(.semibold)
                        .foregroundStyle(c.foreground).lineLimit(1)
                    Spacer(minLength: 0)
                    Text(UsageText.when(limit.resetsAt, now: now)).opFont(.mono).foregroundStyle(c.mutedForeground).lineLimit(1)
                }
            }
        }
        .accessibilityElement(children: .combine)
    }

    private func subtitle(_ account: UsageStore.Account) -> String {
        let several = accounts.filter { $0.harness == account.harness }.count > 1
        return [account.usage.plan ?? "", several ? account.machines.joined(separator: ", ") : ""]
            .filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

struct UsageSheet: View {
    let accounts: [UsageStore.Account]
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c
    @State private var contentHeight: CGFloat = 0

    var body: some View {
        NavigationStack {
            ScrollView {
                TimelineView(.everyMinute) { context in
                    UsageDetail(accounts: accounts, now: context.date)
                }
                .padding(16)
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { contentHeight = $0 }
            }
            .background(c.background)
            .navigationTitle("Usage")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button { dismiss() } label: { OPIcon.x.view(size: 14).foregroundStyle(c.mutedForeground) }
                        .opStyle(.ghost, size: .icon)
                        .accessibilityLabel("Close")
                        .keyboardShortcut(.cancelAction)
                }
            }
            .toolbarBackground(c.background, for: .navigationBar)
        }
        .presentationDetents(contentHeight > 0 ? [.height(contentHeight + 72), .large] : [.medium, .large])
        .presentationDragIndicator(.visible)
    }
}

/// Reads the store in its own body, so the open sheet follows a refresh.
struct LiveUsageSheet: View {
    let store: UsageStore

    var body: some View {
        UsageSheet(accounts: store.accounts ?? [])
    }
}

struct UsageBar: View {
    let used: Double
    let height: CGFloat
    @Environment(\.op) private var c

    var body: some View {
        let p = UsageText.percent(used)
        let fill: Color = switch UsageText.level(used) {
        case .danger: c.danger
        case .warning: c.warning
        case .normal: c.accent
        }
        GeometryReader { geometry in
            ZStack(alignment: .leading) {
                Capsule().fill(c.border)
                Capsule().fill(fill).frame(width: geometry.size.width * p / 100)
            }
        }
        .frame(height: height)
        .animation(OPMotion.meter, value: p)
        .accessibilityHidden(true)
    }
}

/// Up to three limits as concentric rings, the first outermost; Gemini's rings follow its pools.
struct UsageWheel: View {
    let account: UsageStore.Account
    let side: CGFloat
    @Environment(\.op) private var c

    private static let radii: [CGFloat] = [13.5, 8.5, 3.5]

    private var rings: [CatalogLimit?] {
        let limits = UsageText.summary(account)
        guard account.harness == .gemini else { return Array(limits.prefix(3)) }
        return [limits.first { $0.id.hasPrefix("gemini-") }, limits.first { $0.id.hasPrefix("3p-") },
                limits.first { !$0.id.hasPrefix("gemini-") && !$0.id.hasPrefix("3p-") }]
    }

    var body: some View {
        let scale = side / 32
        ZStack {
            ForEach(Array(rings.enumerated()), id: \.offset) { index, limit in
                if let limit {
                    let r = Self.radii[index] * scale
                    let p = UsageText.percent(limit.usedPercent)
                    Circle().stroke(c.border, lineWidth: 3.25 * scale).frame(width: r * 2, height: r * 2)
                    if p > 0 {
                        Circle().trim(from: 0, to: p / 100)
                            .stroke(color(limit.usedPercent), style: StrokeStyle(lineWidth: 3.25 * scale, lineCap: .round))
                            .rotationEffect(.degrees(-90))
                            .frame(width: r * 2, height: r * 2)
                    }
                }
            }
        }
        .frame(width: side, height: side)
        .accessibilityHidden(true)
    }

    private func color(_ used: Double) -> Color {
        switch UsageText.level(used) {
        case .danger: c.danger
        case .warning: c.warning
        case .normal: c.accent
        }
    }
}

/// The harness mark in a hairline square.
struct UsageHarnessTile: View {
    let harness: Harness
    let size: OPMarkSize
    @Environment(\.op) private var c

    var body: some View {
        OPSessionIcon(harness: harness, size: size, tinted: false)
            .opBorder(c.border, radius: size.radius)
    }
}
