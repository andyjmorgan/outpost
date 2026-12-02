import SwiftUI

/// Debug-only: every token and shared component, for checking against the spec's screenshots.
struct DesignCatalogView: View {
    @AppStorage("outpost.palette") private var palette = OutpostPalette.outpost
    @AppStorage("outpost.appearance") private var appearance = "system"
    @Environment(\.op) private var c

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 28) {
                    controls
                    section("Colour tokens") { swatches }
                    section("Type ramp") { typeRamp }
                    section("Button") { buttons }
                    section("Badge") { badges }
                    section("StatusPill") { pills }
                    section("IconTile") { tiles }
                    section("Callout") { callouts }
                    section("Inputs") { InputsSample() }
                    section("SettingsList") { SettingsSample() }
                    section("PageHeader") { headers }
                    section("ListCard") { lists }
                    section("Marks") { marks }
                    section("JsonTree") { json }
                    section("Toasts") { toasts }
                    section("Logo") { HStack(spacing: 24) { OPLogo(); OPLogo(compact: true, markSize: 48) } }
                }
                .padding(OPSpace.gutter)
            }
            .background(c.background)
            .navigationTitle("Design catalog")
            .navigationBarTitleDisplayMode(.inline)
        }
    }

    private var controls: some View {
        OPSettingsCard {
            OPSettingsRow(label: "Palette") {
                OPPick(label: "Palette", selection: $palette, options: [(.outpost, "Outpost"), (.boring, "Boring")])
            }
            OPSettingsRow(label: "Mode", hint: "Light or dark is kept on this device only.") {
                OPPick(label: "Mode", selection: $appearance, options: [("system", "System"), ("dark", "Dark"), ("light", "Light")])
            }
        }
    }

    private func section<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(title).opFont(.overline).foregroundStyle(c.mutedForeground)
            content()
        }
    }

    private var swatches: some View {
        let tokens: [(String, Color)] = [
            ("background", c.background), ("foreground", c.foreground), ("card", c.card), ("elevated", c.elevated),
            ("sidebar", c.sidebar), ("code", c.code), ("code-foreground", c.codeForeground), ("border", c.border),
            ("border-strong", c.borderStrong), ("muted-foreground", c.mutedForeground),
            ("faint-foreground", c.faintForeground), ("accent", c.accent), ("accent-strong", c.accentStrong),
            ("accent-subtle", c.accentSubtle), ("on-accent", c.onAccent), ("success", c.success),
            ("warning", c.warning), ("danger", c.danger), ("info", c.info), ("plum", c.plum),
        ]
        return LazyVGrid(columns: [GridItem(.adaptive(minimum: 110), spacing: 8)], spacing: 8) {
            ForEach(tokens, id: \.0) { name, color in
                VStack(alignment: .leading, spacing: 4) {
                    RoundedRectangle(cornerRadius: OPRadius.md).fill(color).frame(height: 36)
                        .opBorder(c.border, radius: OPRadius.md)
                    Text(name).opFont(.monoSmall).foregroundStyle(c.mutedForeground)
                }
            }
        }
    }

    private var typeRamp: some View {
        VStack(alignment: .leading, spacing: 6) {
            ForEach(Array(OPFont.allCases.enumerated()), id: \.offset) { _, style in
                HStack(alignment: .firstTextBaseline) {
                    Text(String(describing: style)).opFont(.monoSmall).foregroundStyle(c.faintForeground).frame(width: 110, alignment: .leading)
                    Text("Outpost 0123").opFont(style).foregroundStyle(c.foreground)
                }
            }
        }
    }

    private var buttons: some View {
        let variants: [(OPButtonVariant, String)] = [(.primary, "Primary"), (.secondary, "Secondary"), (.outline, "Outline"),
                                                     (.ghost, "Ghost"), (.danger, "Danger"), (.link, "Link")]
        return VStack(alignment: .leading, spacing: 10) {
            ForEach(variants, id: \.1) { variant, name in
                HStack(spacing: 8) {
                    Button(name) {}.opStyle(variant)
                    Button { } label: { Label(name, systemImage: "plus") }.opStyle(variant, size: .small)
                    Button { } label: { OPIcon.plus.view(size: 14) }.opStyle(variant, size: .icon).accessibilityLabel("Add")
                    Button(name) {}.opStyle(variant).disabled(true)
                }
            }
        }
    }

    private var badges: some View {
        FlowRow {
            ForEach(OPBadge.Variant.allCases, id: \.self) { OPBadge(text: "\($0)".capitalized, variant: $0) }
        }
    }

    private var pills: some View {
        VStack(alignment: .leading, spacing: 8) {
            FlowRow {
                OPStatusPill(tone: .muted, label: "Idle", medium: true)
                OPStatusPill(tone: .info, label: "Starting", live: true)
                OPStatusPill(tone: .accent, label: "Working", live: true)
                OPStatusPill(tone: .warning, label: "Needs you")
                OPStatusPill(tone: .danger, label: "Failed")
                OPStatusPill(tone: .success, label: "Online")
            }
        }
    }

    private var tiles: some View {
        HStack(spacing: 8) {
            ForEach(OutpostTone.allCases, id: \.self) { OPIconTile(icon: .monitor, tone: $0) }
        }
    }

    private var callouts: some View {
        VStack(spacing: 8) {
            OPCallout(tone: .info) { Text("Sessions you start here run on this machine.") }
            OPCallout(tone: .warning) { Text("This machine is offline. It will reconnect by itself when it is back on the network.") }
            OPCallout(tone: .danger) {
                VStack(alignment: .leading, spacing: 4) {
                    Text("This machine’s identity has changed").opFont(.bodyStrong)
                    Text("It is using a different key than the last time this device connected. That is expected if you reinstalled the agent on it. If you did not, do not continue.")
                        .foregroundStyle(c.mutedForeground)
                    Button("I reinstalled it, connect anyway", role: .destructive) {}.opStyle(.danger, size: .small).padding(.top, 8)
                }
            }
        }
    }

    private var headers: some View {
        VStack(alignment: .leading, spacing: 20) {
            OPPageHeader(title: "Machines", description: "Every machine signed in to your account.") {
                Button { } label: { OPIcon.plus.view(size: 14) }.opStyle(.primary, size: .icon).accessibilityLabel("Add a machine")
            }
            OPPageHeader(title: "Machines", description: "Every machine signed in to your account.") {
                Button { } label: { Label("Add a machine", systemImage: "plus") }.opStyle(.primary)
            }
            .environment(\.layoutIsRegular, true)
        }
    }

    private var lists: some View {
        VStack(spacing: 12) {
            OPListCard {
                ForEach(["studio", "attic-box"], id: \.self) { name in
                    Button {} label: {
                        HStack(spacing: 12) {
                            OPIconTile(icon: .monitor, tone: name == "studio" ? .success : .muted)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(name).opFont(.bodyMedium).foregroundStyle(c.foreground)
                                Text("macOS · arm64").opFont(.footnote).foregroundStyle(c.mutedForeground)
                            }
                            Spacer()
                            OPIcon.chevronRight.view(size: 12).foregroundStyle(c.faintForeground)
                        }
                        .padding(.horizontal, 16).padding(.vertical, 12)
                    }
                    .buttonStyle(OPRowButtonStyle())
                }
            }
            OPListCard {
                OPListEmpty(icon: .monitor, title: "No machines yet", hint: "Add a machine to start sessions on it.") {
                    Button { } label: { Label("Add a machine", systemImage: "plus") }.opStyle(.primary)
                }
            }
        }
    }

    private var marks: some View {
        HStack(spacing: 12) {
            OPSessionIcon(harness: .claude, size: .md)
            OPSessionIcon(harness: .codex, size: .md, working: true)
            OPSessionIcon(harness: .claude, size: .lg, count: 2)
            OPSessionIcon(harness: .codex, size: .sm, dim: true)
            OPSessionIcon(harness: .claude, agent: (name: "Navi", iconURL: nil), size: .md)
            OPPulseDots()
        }
    }

    private var json: some View {
        OPJsonTree(value: OrderedJSON.parse(#"{"command":"ls -la","cwd":"/tmp","timeout":30,"background":false,"env":null,"args":["-l","-a"],"nested":{"one":1}}"#)!)
    }

    private var toasts: some View {
        VStack(spacing: 8) {
            OPToastView(toast: OPToast(id: "1", kind: .loading, title: "Reconnecting to your machine…", trailing: "Try 2 of 5", oneLine: true)) {}
            OPToastView(toast: OPToast(id: "2", kind: .success, title: "Reconnected to your machine", oneLine: true)) {}
            OPToastView(toast: OPToast(id: "3", kind: .error, title: "Could not reconnect to your machine", trailing: "Offline",
                                       actionLabel: "Retry", action: {}, oneLine: true)) {}
            OPToastView(toast: OPToast(id: "4", kind: .needsYou, title: "studio needs you", description: "Approve running ls -la")) {}
        }
    }
}

/// Lays out children in rows that wrap.
struct FlowRow: Layout {
    var spacing: CGFloat = 8

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let rows = arrange(subviews, width: proposal.width ?? .infinity)
        return CGSize(width: proposal.width ?? rows.map(\.width).max() ?? 0, height: rows.last.map { $0.y + $0.height } ?? 0)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        for row in arrange(subviews, width: bounds.width) {
            var x = bounds.minX
            for index in row.indices {
                let size = subviews[index].sizeThatFits(.unspecified)
                subviews[index].place(at: CGPoint(x: x, y: bounds.minY + row.y), proposal: .unspecified)
                x += size.width + spacing
            }
        }
    }

    private struct Row { var indices: [Int] = []; var y: CGFloat = 0; var width: CGFloat = 0; var height: CGFloat = 0 }

    private func arrange(_ subviews: Subviews, width: CGFloat) -> [Row] {
        var rows: [Row] = [Row()]
        for (index, subview) in subviews.enumerated() {
            let size = subview.sizeThatFits(.unspecified)
            if !rows[rows.count - 1].indices.isEmpty, rows[rows.count - 1].width + spacing + size.width > width {
                let last = rows[rows.count - 1]
                rows.append(Row(y: last.y + last.height + spacing))
            }
            var row = rows[rows.count - 1]
            row.width += (row.indices.isEmpty ? 0 : spacing) + size.width
            row.height = max(row.height, size.height)
            row.indices.append(index)
            rows[rows.count - 1] = row
        }
        return rows
    }
}

private struct InputsSample: View {
    @State private var name = "Release notes"
    @State private var path = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            OPFormField(label: "Name", required: true, hint: "Shown in the sidebar and on Activity.") {
                TextField("", text: $name).opField()
            }
            OPFormField(label: "Folder") {
                TextField("", text: $path, prompt: Text("~/work")).opField(mono: true)
                    .autocorrectionDisabled().textInputAutocapitalization(.never)
            }
            TextField("", text: .constant("Disabled")).opField().disabled(true)
        }
    }
}

private struct SettingsSample: View {
    @State private var quiet = true
    @State private var palette = OutpostPalette.outpost
    @State private var harness = Harness.claude.rawValue
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            OPSettingsCard {
                OPSettingsRow(label: "Quiet mode", hint: "Fold each run of steps into one line.") {
                    Toggle("", isOn: $quiet).labelsHidden().tint(c.accent).accessibilityLabel("Quiet mode")
                }
                OPSettingsRow(label: "Folder") {
                    Text("~/work/outpost").opFont(.mono).foregroundStyle(c.foreground).lineLimit(1).truncationMode(.middle)
                }
            }
            OPOptionCards(selection: $palette, options: OutpostPalette.allCases, accessibilityLabel: "Palette") { option in
                VStack(alignment: .leading, spacing: 2) {
                    Text(option == .outpost ? "Outpost" : "Boring").opFont(.bodyMedium).foregroundStyle(c.foreground)
                    Text(option == .outpost ? "Sage and graphite" : "Neutral greys").opFont(.footnote).foregroundStyle(c.mutedForeground)
                }
            }
            OPSegmented(selection: $harness, options: ["claude", "codex"]) { option in
                Image(option == "claude" ? "HarnessClaude" : "HarnessCodex").resizable().scaledToFit().frame(width: 16, height: 16)
                Text(option == "claude" ? "Claude Code" : "Codex")
            }
        }
    }
}
