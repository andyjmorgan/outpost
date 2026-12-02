#if DEBUG
import OutpostWire
import SwiftUI

/// Debug-only: the usage block and sheet on fixed data.
struct UsageGallery: View {
    @State private var sheet: Shown?
    @Environment(\.op) private var c

    var body: some View {
        PageScroll(maxWidth: OPSize.dialog) {
            label("nav · two accounts, tap for the sheet")
            nav(Self.both)
            label("nav · warning and danger")
            nav(Self.high)
            label("nav · one account on two machines")
            nav(Self.split)
            label("nav · no accounts")
            Text("The block is left out.").opFont(.footnote).foregroundStyle(c.faintForeground)

            label("sheet · inline")
            TimelineView(.everyMinute) { context in
                UsageDetail(accounts: Self.both + Self.split, now: context.date)
            }
            label("sheet · no reset times")
            UsageDetail(accounts: Self.noResets, now: .now)
        }
        .navigationTitle("Usage gallery")
        .navigationBarTitleDisplayMode(.inline)
        .sheet(item: $sheet) { UsageSheet(accounts: $0.accounts) }
    }

    private struct Shown: Identifiable {
        let accounts: [UsageStore.Account]
        var id: String { accounts.map(\.id).joined(separator: ",") }
    }

    private func nav(_ accounts: [UsageStore.Account]) -> some View {
        UsageNavItem(accounts: accounts) { sheet = Shown(accounts: accounts) }
            .padding(.horizontal, 12).padding(.vertical, 6)
            .frame(width: OPSize.sidebar)
            .background(c.sidebar)
            .opBorder(c.border, radius: OPRadius.sm)
    }

    private func label(_ text: String) -> some View {
        Text(text).opFont(.overline).foregroundStyle(c.faintForeground).padding(.top, 8)
    }

    private static func at(_ seconds: TimeInterval) -> String {
        ISO8601DateFormatter().string(from: Date.now.addingTimeInterval(seconds))
    }

    private static func account(_ harness: Harness, plan: String?, machines: [String], _ limits: [CatalogLimit]) -> UsageStore.Account {
        let usage = UsageReadResult(limits: limits, plan: plan, fetchedAt: at(0))
        return UsageStore.Account(id: UsageStore.fingerprint(harness, usage) + machines.joined(), harness: harness, usage: usage, machines: machines)
    }

    static let both = [
        account(.claude, plan: "Claude Ultra", machines: ["studio-mac"], [
            CatalogLimit(id: "five_hour", label: "Session", usedPercent: 18, resetsAt: at(2 * 3600 + 14 * 60)),
            CatalogLimit(id: "seven_day", label: "Weekly", usedPercent: 42, resetsAt: at(3 * 86400 + 13 * 3600)),
            CatalogLimit(id: "seven_day_fable", label: "Weekly · Fable", usedPercent: 61, resetsAt: at(3 * 86400 + 13 * 3600)),
        ]),
        account(.codex, plan: "ChatGPT", machines: ["studio-mac"], [
            CatalogLimit(id: "primary", label: "5 hour", usedPercent: 4, resetsAt: at(41 * 60)),
            CatalogLimit(id: "secondary", label: "Weekly", usedPercent: 27, resetsAt: at(5 * 86400 + 2 * 3600)),
        ]),
    ]

    static let high = [
        account(.claude, plan: "Claude Max", machines: ["studio-mac"], [
            CatalogLimit(id: "five_hour", label: "Session", usedPercent: 93, resetsAt: at(38 * 60)),
            CatalogLimit(id: "seven_day", label: "Weekly", usedPercent: 78, resetsAt: at(86400 + 4 * 3600)),
            CatalogLimit(id: "seven_day_fable", label: "Weekly · Fable", usedPercent: 104, resetsAt: at(86400 + 4 * 3600)),
        ]),
    ]

    static let split = [
        account(.claude, plan: "Claude Ultra", machines: ["studio-mac", "pi-garage"], [
            CatalogLimit(id: "seven_day", label: "Weekly", usedPercent: 12, resetsAt: at(6 * 86400 + 3600)),
        ]),
        account(.claude, plan: "Claude Pro", machines: ["work-laptop"], [
            CatalogLimit(id: "seven_day", label: "Weekly", usedPercent: 55, resetsAt: at(2 * 86400 + 7 * 3600)),
        ]),
    ]

    static let noResets = [
        account(.codex, plan: nil, machines: ["pi-garage"], [
            CatalogLimit(id: "primary", label: "5 hour", usedPercent: 0),
            CatalogLimit(id: "secondary", label: "Weekly", usedPercent: 9),
        ]),
    ]
}
#endif
