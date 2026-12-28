import OutpostModel
import OutpostTransport
import SwiftUI

/// A small uppercase title with an optional note on the right, then plain rows with hairlines.
struct MachineSection<Content: View>: View {
    let title: String
    var note: String?
    @ViewBuilder var content: Content
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 12) {
                Text(title).opFont(.overline).foregroundStyle(c.mutedForeground).accessibilityAddTraits(.isHeader)
                Spacer(minLength: 0)
                if let note { Text(note).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1) }
            }
            .padding(.bottom, 6)
            Group(subviews: content) { rows in
                ForEach(Array(rows.enumerated()), id: \.offset) { index, row in
                    Rectangle().fill(c.border).frame(height: index == 0 ? 1 : 0.5)
                    row
                }
            }
        }
    }
}

// MARK: - Software

struct SoftwareItem: Identifiable {
    enum Kind { case claude, codex, gemini, grok, opencode, pi, agent }
    let kind: Kind
    let version: String
    var latest: String?
    /// The version an automatic update failed to reach, while the CLI is still behind it.
    var failed: String?
    var id: Kind { kind }

    var tool: String {
        switch kind {
        case .codex: "codex"
        case .gemini: "antigravity"
        case .grok: "grok"
        case .opencode: "opencode"
        case .pi: "pi"
        case .claude: "claude"
        case .agent: "host"
        }
    }

    var name: String {
        switch kind {
        case .claude: "Claude Code"
        case .codex: "Codex"
        case .gemini: "Gemini"
        case .grok: "Grok"
        case .opencode: "OpenCode"
        case .pi: "Pi"
        case .agent: "Outpost agent"
        }
    }
}

struct SoftwareList: View {
    let items: [SoftwareItem]
    let busy: String?
    let canUpdate: Bool
    var hostUpdate: (() -> Void)? = nil
    /// Update CLIs when idle, on or off; nil hides it (the Labs switch is off, or the machine lacks it).
    var autoUpdate: Bool? = nil
    var setAutoUpdate: (Bool) -> Void = { _ in }
    let update: (String) -> Void
    @Environment(\.op) private var c
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    var body: some View {
        MachineSection(title: "Software") {
            ForEach(items.filter { $0.kind != .agent }) { item in
                row(item)
            }
            if let autoUpdate, items.contains(where: { $0.kind != .agent }) {
                autoRow(autoUpdate)
            }
            ForEach(items.filter { $0.kind == .agent }) { item in
                row(item)
            }
        }
    }

    private func autoRow(_ on: Bool) -> some View {
        Toggle(isOn: Binding(get: { on }, set: { setAutoUpdate($0) })) {
            VStack(alignment: .leading, spacing: 2) {
                Text("Update CLIs when idle").opFont(.callout).foregroundStyle(c.mutedForeground)
                Text("A day after a new version is out, while none of its sessions is working.")
                    .opFont(.footnote).foregroundStyle(c.faintForeground)
            }
        }
        .tint(c.accent)
        .disabled(!canUpdate || busy != nil)
        .frame(minHeight: 44)
        .padding(.vertical, 6)
    }

    private func row(_ item: SoftwareItem) -> some View {
        let updating = busy == item.tool
        let stacked = dynamicTypeSize.isAccessibilitySize
        let layout = stacked ? AnyLayout(VStackLayout(alignment: .leading, spacing: 6)) : AnyLayout(HStackLayout(spacing: 10))
        return layout {
            HStack(spacing: 10) {
                mark(item.kind)
                VStack(alignment: .leading, spacing: 1) {
                    Text(item.name).opFont(.calloutMedium).foregroundStyle(c.foreground).lineLimit(stacked ? nil : 1)
                    if let failed = item.failed {
                        Text("Automatic update to \(failed) failed").opFont(.footnote).foregroundStyle(c.danger)
                            .lineLimit(stacked ? nil : 1)
                    }
                }
            }
            if !stacked { Spacer(minLength: 8) }
            Group {
                if let latest = item.latest, !updating {
                    Text("\(item.version) → \(latest)")
                } else {
                    Text(item.version)
                }
            }
            .opFont(.monoCode).foregroundStyle(c.mutedForeground).lineLimit(stacked ? nil : 1).fixedSize(horizontal: !stacked, vertical: false)
            .textSelection(.enabled)
            if item.kind == .agent ? hostUpdate != nil : item.latest != nil || updating {
                Button {
                    if item.kind == .agent { hostUpdate?() } else { update(item.tool) }
                } label: {
                    if updating {
                        ProgressView().controlSize(.mini).tint(c.accent).frame(width: 30)
                    } else {
                        Text("Update")
                    }
                }
                .opStyle(.accentOutline, size: .small)
                .disabled(!canUpdate || busy != nil)
                .accessibilityLabel("Update \(item.name)")
                .accessibilityValue(item.latest.map { "to \($0)" } ?? "")
            }
        }
        .frame(minHeight: 44)
        .padding(.vertical, stacked ? 8 : 0)
        .contextMenu {
            Button("Copy Version") { UIPasteboard.general.string = item.version }
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(item.name), version \(item.version)" + (item.latest.map { ", update to \($0) available" } ?? "")
                            + (item.failed.map { ", automatic update to \($0) failed" } ?? ""))
    }

    @ViewBuilder private func mark(_ kind: SoftwareItem.Kind) -> some View {
        switch kind {
        case .claude: OPSessionIcon(harness: .claude, size: .inline).frame(width: 20, height: 20)
        case .codex: OPSessionIcon(harness: .codex, size: .inline).frame(width: 20, height: 20)
        case .gemini: OPSessionIcon(harness: .gemini, size: .inline).frame(width: 20, height: 20)
        case .grok: OPSessionIcon(harness: .grok, size: .inline).frame(width: 20, height: 20)
        case .opencode: OPSessionIcon(harness: .opencode, size: .inline).frame(width: 20, height: 20)
        case .pi: OPSessionIcon(harness: .pi, size: .inline).frame(width: 20, height: 20)
        case .agent: Image("BrandMark").resizable().scaledToFit().frame(width: 16, height: 16).frame(width: 20, height: 20)
                .accessibilityHidden(true)
        }
    }
}

// MARK: - Storage

struct StorageList: View {
    let disks: [MetricsReading.Disk]
    @Environment(\.op) private var c
    @Environment(\.layoutIsRegular) private var regular
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    static let nearlyFull = 90.0

    var body: some View {
        MachineSection(title: "Storage", note: MachineText.volumes(disks.count)) {
            ForEach(Array(disks.enumerated()), id: \.offset) { _, disk in row(disk) }
        }
    }

    private func row(_ disk: MetricsReading.Disk) -> some View {
        let pct = 100 * disk.used / disk.total
        let full = pct >= Self.nearlyFull
        let shown = MetricsFormat.round(pct)
        let caption = full ? "\(shown)% used, nearly full"
            : "\(shown)% used, \(MetricsFormat.bytes(max(0, disk.total - disk.used))) free"
        let stacked = dynamicTypeSize.isAccessibilitySize
        let layout = stacked ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4))
            : AnyLayout(HStackLayout(alignment: .firstTextBaseline, spacing: 12))
        return VStack(alignment: .leading, spacing: 8) {
            layout {
                HStack(spacing: 0) {
                    Text(disk.mount).foregroundStyle(c.foreground)
                    if regular, !disk.fs.isEmpty { Text(" (\(disk.fs))").foregroundStyle(c.faintForeground) }
                }
                .opFont(.mono).lineLimit(stacked ? 2 : 1).truncationMode(.middle)
                if !stacked { Spacer(minLength: 0) }
                Text(MetricsFormat.usage(disk.used, of: disk.total)).opFont(.mono).foregroundStyle(c.mutedForeground)
                    .fixedSize(horizontal: !stacked, vertical: false)
            }
            Capsule().fill(c.elevated).frame(height: 6)
                .overlay(alignment: .leading) {
                    GeometryReader { geo in
                        Rectangle().fill(full ? c.danger : c.accent)
                            .frame(width: geo.size.width * min(max(pct, 0), 100) / 100)
                    }
                }
                .clipShape(Capsule())
                .animation(OPMotion.meter, value: pct)
            Text(caption).opFont(full ? .caption2 : .caption2).fontWeight(full ? .semibold : nil)
                .foregroundStyle(full ? c.danger : c.mutedForeground)
        }
        .padding(.vertical, 10)
        .contextMenu {
            Button("Copy Mount Point") { UIPasteboard.general.string = disk.mount }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(disk.mount), \(caption)")
        .accessibilityHint(disk.fs)
    }
}

// MARK: - Busiest processes

struct ProcessList: View {
    let top: [MetricsReading.Process]
    let running: Double?
    @Environment(\.op) private var c
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    static let count = 6

    var body: some View {
        let rows = Array(top.sorted { $0.cpu > $1.cpu }.prefix(Self.count))
        MachineSection(title: "Busiest processes", note: running.map { "\(MetricsFormat.count(Int($0))) running" }) {
            if dynamicTypeSize.isAccessibilitySize {
                ForEach(rows, id: \.pid) { p in stackedRow(p) }
            } else {
                grid(rows)
            }
        }
    }

    private func label(_ p: MetricsReading.Process) -> String {
        "\(p.name), CPU \(MetricsFormat.percent(p.cpu)), memory \(MetricsFormat.bytes(p.rss))" + (p.user.isEmpty ? "" : ", run by \(p.user)")
    }

    private func stackedRow(_ p: MetricsReading.Process) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(p.name).opFont(.footnote).foregroundStyle(c.foreground)
            Text("\(MetricsFormat.percent(p.cpu)) · \(MetricsFormat.bytes(p.rss))").opFont(.mono).foregroundStyle(c.mutedForeground)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, 8)
        .contextMenu { Button("Copy Name") { UIPasteboard.general.string = p.name } }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(label(p))
    }

    private func grid(_ rows: [MetricsReading.Process]) -> some View {
        Grid(horizontalSpacing: 12, verticalSpacing: 0) {
            GridRow {
                Text("Name").frame(maxWidth: .infinity, alignment: .leading)
                Text("CPU").gridColumnAlignment(.trailing).accessibilityHint("Share of one core")
                Text("Memory").gridColumnAlignment(.trailing)
            }
            .opFont(.overline).foregroundStyle(c.faintForeground)
            .padding(.vertical, 8)
            .accessibilityElement(children: .ignore)
            ForEach(Array(rows.enumerated()), id: \.element.pid) { _, p in
                GridRow {
                    Rectangle().fill(c.border).frame(height: 0.5).gridCellColumns(3).gridCellUnsizedAxes(.horizontal)
                }
                GridRow {
                    Text(p.name).opFont(.footnote).foregroundStyle(c.foreground).lineLimit(1)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    Text(MetricsFormat.percent(p.cpu)).opFont(.mono).foregroundStyle(c.mutedForeground).frame(minWidth: 44, alignment: .trailing)
                    Text(MetricsFormat.bytes(p.rss)).opFont(.mono).foregroundStyle(c.mutedForeground).frame(minWidth: 60, alignment: .trailing)
                }
                .padding(.vertical, 7)
                .contextMenu { Button("Copy Name") { UIPasteboard.general.string = p.name } }
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(label(p))
            }
        }
        .animation(.default, value: rows.map(\.pid))
    }
}

// MARK: - Callouts

/// The machine answered with a different key than the one pinned here.
struct KeyChangedCallout: View {
    let busy: Bool
    let accept: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        OPCallout(tone: .danger) {
            VStack(alignment: .leading, spacing: 4) {
                Text("This machine’s key has changed").opFont(.bodyStrong)
                Text("Expected if you reinstalled the agent. If you didn’t, don’t connect.")
                    .opFont(.footnote).foregroundStyle(c.mutedForeground)
                Button("Connect anyway", action: accept)
                    .opStyle(.dangerOutline, size: .small)
                    .disabled(busy)
                    .padding(.top, 8)
            }
        }
    }
}

struct SignInToPairCallout: View {
    let message: String
    let signedIn: () -> Void
    @Environment(Auth.self) private var auth: Auth?

    var body: some View {
        OPCallout(tone: .danger) {
            VStack(alignment: .leading, spacing: 8) {
                Text(message).opFont(.footnote)
                if let auth {
                    Button("Sign in again") {
                        Task {
                            await auth.signIn()
                            if auth.signInError == nil { signedIn() }
                        }
                    }
                    .opStyle(.dangerOutline, size: .small)
                    .disabled(auth.signingIn)
                }
            }
        }
    }
}

struct FinalErrorCallout: View {
    let message: String
    let code: String
    @Environment(\.op) private var c

    var body: some View {
        OPCallout(tone: .danger) {
            VStack(alignment: .leading, spacing: 4) {
                Text(message).opFont(.footnote)
                Text(code).opFont(.monoSmall).foregroundStyle(c.mutedForeground).textSelection(.enabled)
            }
        }
    }
}
