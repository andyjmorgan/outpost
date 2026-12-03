import OutpostModel
import SwiftUI

/// Processor, Memory, Load and Network: the value now and the last five minutes. Tap a header to open all four.
struct PerformanceSection: View {
    let status: MetricsStatus
    let readings: [MetricsReading]
    @AppStorage("outpost-perf-open") private var open = false
    @Environment(\.op) private var c
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let note = status.note {
                Text(note).opFont(.footnote).foregroundStyle(c.mutedForeground)
                    .accessibilityAddTraits(.updatesFrequently)
            }
            if status != .unavailable {
                grid(columns: dynamicTypeSize.isAccessibilitySize ? 1 : width >= 760 ? 4 : 2, gap: width >= 760 ? 12 : 8)
            }
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
    }

    @State private var width: CGFloat = 0

    private func grid(columns: Int, gap: CGFloat) -> some View {
        let tiles = self.tiles
        return Grid(horizontalSpacing: gap, verticalSpacing: gap) {
            ForEach(Array(stride(from: 0, to: tiles.count, by: columns)), id: \.self) { start in
                GridRow {
                    ForEach(tiles[start..<min(start + columns, tiles.count)]) { tile in
                        MetricTile(tile: tile, times: times, open: open) { toggle() }
                            .frame(maxHeight: .infinity, alignment: .top)
                    }
                }
            }
        }
        .fixedSize(horizontal: false, vertical: true)
    }

    private func toggle() {
        UISelectionFeedbackGenerator().selectionChanged()
        withAnimation(reduceMotion ? nil : .snappy(duration: 0.2)) { open.toggle() }
    }

    private var times: [Double] { readings.map(\.t) }

    private var tiles: [MetricTile.Model] {
        let r = readings.last
        let accent = c.accent, info = c.info
        let rates = MetricsWindow.netRates(readings)
        let percent: (Double?) -> String = { $0.map(MetricsFormat.percent) ?? "—" }
        let load: (Double?) -> String = { $0.map { MetricsFormat.fixed($0, 2) } ?? "—" }
        let rate: (Double?) -> String = { $0.map(MetricsFormat.rate) ?? "—" }
        let short: (Double?) -> String = { $0.map(MetricsFormat.rateShort) ?? "—" }

        let busiest = r?.cores.max()
        let cpuCaption = r.flatMap { $0.cores.isEmpty ? nil : $0 }.map { r in
            MachineText.cores(r.cores.count) + (busiest.map { ", busiest \(MetricsFormat.percent($0))" } ?? "")
        } ?? "In use"
        let memCaption = r.flatMap { r in r.memUsed.flatMap { used in r.memTotal.map { MetricsFormat.usage(used, of: $0) } } } ?? "In use"
        let swap: String = {
            guard let r, let total = r.swapTotal else { return "—" }
            return total == 0 ? "none" : percent(r.swapPercent)
        }()
        return [
            .init(id: "cpu", title: "Processor", icon: .cpu, caption: cpuCaption,
                  headline: r?.cpu.map { "\(MetricsFormat.round($0))" }, unit: "%", label: "Processor in use",
                  series: [MetricSeries(name: "Processor", values: readings.map(\.cpu), color: accent)], max: 100,
                  format: MetricsFormat.percent,
                  stats: [("User", percent(r?.user)), ("System", percent(r?.system)), ("Disk wait", percent(r?.iowait))]),
            .init(id: "memory", title: "Memory", icon: .memoryStick, caption: memCaption,
                  headline: r?.memoryPercent.map { "\(MetricsFormat.round($0))" }, unit: "%", label: "Memory in use",
                  series: [MetricSeries(name: "Memory", values: readings.map(\.memoryPercent), color: accent)], max: 100,
                  format: MetricsFormat.percent,
                  stats: [("Cached", r?.memCached.map(MetricsFormat.bytes) ?? "—"), ("Swap", swap)]),
            .init(id: "load", title: "Load", icon: .activity, caption: "1 minute average",
                  headline: (r?.load.first ?? nil).map { MetricsFormat.fixed($0, 2) }, unit: nil, label: "Load average",
                  series: [MetricSeries(name: "Load", values: readings.map { $0.load.first ?? nil }, color: accent)], max: nil,
                  format: { MetricsFormat.fixed($0, 2) },
                  stats: [("5 min", load(r?.load.dropFirst().first ?? nil)), ("15 min", load(r?.load.last ?? nil))]),
            .init(id: "network", title: "Network", icon: .network, caption: "Download, Upload", headline: nil, unit: nil,
                  label: "Network traffic",
                  series: [MetricSeries(name: "Down", values: rates.down, color: accent),
                           MetricSeries(name: "Up", values: rates.up, color: info, dashed: true)], max: nil,
                  format: MetricsFormat.rate,
                  stats: [("Down", rate(rates.down.last ?? nil)), ("Up", rate(rates.up.last ?? nil)),
                          ("Peak down", rate(MetricsWindow.peak(rates.down))), ("Peak up", rate(MetricsWindow.peak(rates.up)))],
                  directions: (short(rates.down.last ?? nil), short(rates.up.last ?? nil))),
        ]
    }
}

struct MetricTile: View {
    struct Model: Identifiable {
        let id: String
        let title: String
        let icon: OPIcon
        let caption: String
        let headline: String?
        let unit: String?
        let label: String
        let series: [MetricSeries]
        let max: Double?
        let format: @Sendable (Double) -> String
        let stats: [(String, String)]
        var directions: (down: String, up: String)?
    }

    let tile: Model
    let times: [Double]
    let open: Bool
    let toggle: () -> Void
    @State private var selected: Int?
    @Environment(\.op) private var c
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button(action: toggle) { header }
                .buttonStyle(.plain)
                .contentShape(Rectangle().inset(by: -12))
                .accessibilityLabel(accessibilityLabel)
                .accessibilityValue(MetricAreaChart.summary(label: tile.label, series: tile.series, format: tile.format))
                .accessibilityHint(open ? "Double-tap to hide details" : "Double-tap to show details")
            MetricAreaChart(times: times, series: tile.series, max: tile.max, spark: !open, selected: $selected)
                .accessibilityElement()
                .accessibilityLabel(tile.label)
                .accessibilityChartDescriptor(MetricChartDescriptor(title: tile.label, times: times, series: tile.series,
                                                                    top: MetricAreaChart.top(tile.series, max: tile.max),
                                                                    format: tile.format))
            if open {
                FlowLayout(spacing: 12, lineSpacing: 2) {
                    ForEach(tile.stats, id: \.0) { label, value in
                        HStack(spacing: 6) {
                            Text(label).opFont(.caption2).foregroundStyle(c.mutedForeground)
                            Text(value).opFont(.monoSmall).foregroundStyle(c.foreground).lineLimit(1)
                        }
                        .accessibilityElement(children: .combine)
                    }
                }
            }
        }
        .padding(.vertical, 10)
        .padding(.horizontal, 12)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .opBorder(c.border, radius: OPRadius.lg)
    }

    private var header: some View {
        let stacked = dynamicTypeSize.isAccessibilitySize
        let layout = stacked ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4)) : AnyLayout(HStackLayout(spacing: 8))
        return layout {
            HStack(spacing: 6) {
                tile.icon.view(size: 14)
                if tile.directions == nil { Text(tile.title).opFont(.overline).lineLimit(1) }
            }
            .foregroundStyle(c.mutedForeground)
            Spacer(minLength: 0)
            if let selected, selected < times.count {
                readout(selected)
            } else if let directions = tile.directions {
                HStack(spacing: 8) {
                    direction(.arrowDown, directions.down, c.accent)
                    direction(.arrowUp, directions.up, c.info)
                }
            } else {
                HStack(alignment: .firstTextBaseline, spacing: 1) {
                    Text(tile.headline ?? "—").font(.custom(OPFont.Face.monoMedium, size: 14)).fontWeight(.semibold)
                        .foregroundStyle(c.foreground).monospacedDigit()
                    if tile.headline != nil, let unit = tile.unit {
                        Text(unit).font(.custom(OPFont.Face.mono, size: 11)).foregroundStyle(c.mutedForeground)
                    }
                }
            }
        }
        .frame(minHeight: 21)
        .frame(height: stacked ? nil : 21)
    }

    private func direction(_ icon: OPIcon, _ value: String, _ color: Color) -> some View {
        HStack(spacing: 2) {
            icon.view(size: 11).foregroundStyle(color)
            Text(value).font(.custom(OPFont.Face.monoMedium, size: 12)).fontWeight(.semibold).foregroundStyle(c.foreground)
                .lineLimit(1).monospacedDigit()
        }
    }

    /// While scrubbing, the header shows the value under the finger in place of the value now.
    private func readout(_ index: Int) -> some View {
        let values = tile.series.map { s in index < s.values.count ? s.values[index] : nil }
        let text = tile.directions != nil
            ? "↓\(values[0].map(MetricsFormat.rateShort) ?? "—") ↑\(values[1].map(MetricsFormat.rateShort) ?? "—")"
            : values[0].map(tile.format) ?? "—"
        return HStack(spacing: 4) {
            Text(text).foregroundStyle(c.foreground)
            Text(MetricsFormat.ago((times.last ?? 0) - times[index])).foregroundStyle(c.mutedForeground)
        }
        .font(.custom(OPFont.Face.mono, size: 10.5))
        .lineLimit(1)
        .minimumScaleFactor(0.8)
    }

    private var accessibilityLabel: String {
        if let directions = tile.directions { return "Network, download \(directions.down), upload \(directions.up)" }
        return "\(tile.title), \(tile.caption), \(tile.headline.map { $0 + (tile.unit ?? "") } ?? "—")"
    }
}

/// Left to right, wrapping onto new lines.
struct FlowLayout: Layout {
    var spacing: CGFloat
    var lineSpacing: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? .infinity
        var x: CGFloat = 0, y: CGFloat = 0, line: CGFloat = 0, widest: CGFloat = 0
        for view in subviews {
            let size = view.sizeThatFits(.unspecified)
            if x > 0 && x + size.width > width {
                y += line + lineSpacing
                x = 0
                line = 0
            }
            x += size.width + spacing
            line = max(line, size.height)
            widest = max(widest, x - spacing)
        }
        return CGSize(width: min(widest, width), height: y + line)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var x = bounds.minX, y = bounds.minY, line: CGFloat = 0
        for view in subviews {
            let size = view.sizeThatFits(.unspecified)
            if x > bounds.minX && x + size.width > bounds.maxX {
                y += line + lineSpacing
                x = bounds.minX
                line = 0
            }
            view.place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(size))
            x += size.width + spacing
            line = max(line, size.height)
        }
    }
}
