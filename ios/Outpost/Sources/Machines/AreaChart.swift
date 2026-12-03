import OutpostModel
import SwiftUI
import UIKit

struct MetricSeries {
    let name: String
    let values: [Double?]
    let color: Color
    var dashed = false
}

/// The web's axis-less five-minute chart: a 300 × 64 box stretched to fit, linear segments, gaps at nil.
struct MetricAreaChart: View {
    let times: [Double]
    let series: [MetricSeries]
    var max: Double?
    let spark: Bool
    /// The sample under the finger or pointer, shared with the tile's header.
    @Binding var selected: Int?
    @Environment(\.op) private var c
    @State private var lastHaptic: Int?

    static let width = 300.0, height = 64.0

    private var end: Double { times.last ?? 0 }

    private var top: Double { Self.top(series, max: max) }

    static func top(_ series: [MetricSeries], max: Double?) -> Double {
        if let max { return max }
        let peak = series.flatMap { $0.values.map { $0 ?? 0 } }.reduce(0, Swift.max)
        return peak > 0 ? peak * 1.15 : 1
    }

    private func x(_ t: Double) -> Double {
        Swift.min(1, Swift.max(0, 1 - (end - t) / MetricsWindow.windowMs)) * Self.width
    }

    private func y(_ v: Double) -> Double {
        Self.height - 1.5 - (Swift.min(Swift.max(v, 0), top) / top) * (Self.height - 4)
    }

    /// Unbroken stretches of non-nil values, as points in the 300 × 64 box.
    private func runs(_ values: [Double?]) -> [[CGPoint]] {
        var runs: [[CGPoint]] = [], run: [CGPoint] = []
        for (i, v) in values.enumerated() where i < times.count {
            if let v {
                run.append(CGPoint(x: x(times[i]), y: y(v)))
            } else if !run.isEmpty {
                runs.append(run)
                run = []
            }
        }
        if !run.isEmpty { runs.append(run) }
        return runs
    }

    var body: some View {
        GeometryReader { geo in
            let sx = geo.size.width / Self.width, sy = geo.size.height / Self.height
            let scale = CGAffineTransform(scaleX: sx, y: sy)
            ZStack(alignment: .topLeading) {
                if !spark {
                    Path { p in
                        p.move(to: CGPoint(x: 0, y: 32 * sy))
                        p.addLine(to: CGPoint(x: geo.size.width, y: 32 * sy))
                    }
                    .stroke(c.border, style: StrokeStyle(lineWidth: 1, dash: [2, 4]))
                }
                Rectangle().fill(c.border).frame(height: 1).frame(maxHeight: .infinity, alignment: .bottom)
                ForEach(Array(series.enumerated()), id: \.offset) { _, s in
                    let runs = runs(s.values)
                    if !s.dashed {
                        ForEach(Array(runs.enumerated()), id: \.offset) { _, run in
                            if run.count >= 2 { area(run).applying(scale).fill(gradient(s.color)) }
                        }
                    }
                    Path { p in
                        for run in runs {
                            p.move(to: run[0])
                            run.dropFirst().forEach { p.addLine(to: $0) }
                            if run.count == 1 { p.addLine(to: run[0]) }
                        }
                    }
                    .applying(scale)
                    .stroke(s.color, style: StrokeStyle(lineWidth: s.dashed ? 1.5 : 1.75, lineCap: .round, lineJoin: .round,
                                                        dash: s.dashed ? [4, 3] : []))
                }
                if let selected, selected < times.count {
                    Rectangle().fill(c.mutedForeground).frame(width: 1)
                        .offset(x: x(times[selected]) * sx - 0.5)
                }
            }
            .contentShape(Rectangle())
            .gesture(HorizontalScrub { x in
                if let x { select(at: x, width: geo.size.width) } else { selected = nil; lastHaptic = nil }
            })
            .onContinuousHover { phase in
                switch phase {
                case .active(let p): select(at: p.x, width: geo.size.width)
                case .ended: selected = nil
                }
            }
        }
        .frame(height: spark ? 24 : 64)
        .clipped()
        .transaction { $0.animation = nil }
    }

    private func area(_ run: [CGPoint]) -> Path {
        Path { p in
            p.move(to: run[0])
            run.dropFirst().forEach { p.addLine(to: $0) }
            p.addLine(to: CGPoint(x: run[run.count - 1].x, y: Self.height))
            p.addLine(to: CGPoint(x: run[0].x, y: Self.height))
            p.closeSubpath()
        }
    }

    /// Spans the shape's own bounds, as the web's objectBoundingBox gradient does.
    private func gradient(_ color: Color) -> LinearGradient {
        LinearGradient(colors: [color.opacity(0.24), color.opacity(0)], startPoint: .top, endPoint: .bottom)
    }

    private func select(at px: CGFloat, width: CGFloat) {
        guard !times.isEmpty, width > 0 else { return }
        let vx = px / width * Self.width
        var best = 0, distance = Double.infinity
        for (i, t) in times.enumerated() {
            let d = abs(x(t) - vx)
            if d < distance { (best, distance) = (i, d) }
        }
        if selected != best {
            selected = best
            if lastHaptic != nil { UISelectionFeedbackGenerator().selectionChanged() }
            lastHaptic = best
        }
    }
}

struct MetricChartDescriptor: AXChartDescriptorRepresentable {
    let title: String
    let times: [Double]
    let series: [MetricSeries]
    let top: Double
    let format: @Sendable (Double) -> String

    func makeChartDescriptor() -> AXChartDescriptor {
        let end = times.last ?? 0
        let ago: (Int) -> Double = { (times[$0] - end) / 1000 }
        let format = format
        let x = AXNumericDataAxisDescriptor(title: "Time", range: -MetricsWindow.windowMs / 1000...0, gridlinePositions: []) {
            MetricsFormat.ago(-$0 * 1000)
        }
        let y = AXNumericDataAxisDescriptor(title: title, range: 0...top, gridlinePositions: []) { format($0) }
        let data = series.map { s in
            AXDataSeriesDescriptor(name: s.name, isContinuous: true, dataPoints: s.values.enumerated().compactMap { i, v in
                guard let v, i < times.count else { return nil }
                return AXDataPoint(x: ago(i), y: v)
            })
        }
        return AXChartDescriptor(title: title, summary: MetricAreaChart.summary(label: title, series: series, format: format),
                                 xAxis: x, yAxis: y, additionalAxes: [], series: data)
    }
}

extension MetricAreaChart {
    /// "Processor in use over the last 5 minutes. Now 85%."
    static func summary(label: String, series: [MetricSeries], format: (Double) -> String) -> String {
        guard series.contains(where: { $0.values.contains { $0 != nil } }) else { return "\(label): no readings yet." }
        let now = series.map { s in (s.values.last ?? nil).map(format) ?? "—" }
        if series.count == 1 { return "\(label) over the last 5 minutes. Now \(now[0])." }
        return "\(label) over the last 5 minutes. Now " + zip(series, now).map { "\($0.name) \($1)" }.joined(separator: ", ") + "."
    }
}

/// A sideways drag scrubs; one that starts mostly vertical is left to the page. It also wins over the
/// full-width back swipe, so scrubbing a chart doesn't leave the screen.
struct HorizontalScrub: UIGestureRecognizerRepresentable {
    let changed: (CGFloat?) -> Void

    func makeUIGestureRecognizer(context: Context) -> UIPanGestureRecognizer {
        let pan = UIPanGestureRecognizer()
        pan.delegate = context.coordinator
        return pan
    }

    func handleUIGestureRecognizerAction(_ recognizer: UIPanGestureRecognizer, context: Context) {
        switch recognizer.state {
        case .began, .changed: changed(context.converter.localLocation.x)
        default: changed(nil)
        }
    }

    func makeCoordinator(converter: CoordinateSpaceConverter) -> Coordinator { Coordinator() }

    final class Coordinator: NSObject, UIGestureRecognizerDelegate {
        func gestureRecognizerShouldBegin(_ g: UIGestureRecognizer) -> Bool {
            guard let pan = g as? UIPanGestureRecognizer else { return true }
            let v = pan.velocity(in: pan.view)
            return abs(v.x) > abs(v.y)
        }

        func gestureRecognizer(_ g: UIGestureRecognizer, shouldBeRequiredToFailBy other: UIGestureRecognizer) -> Bool {
            other is UIPanGestureRecognizer
        }
    }
}
