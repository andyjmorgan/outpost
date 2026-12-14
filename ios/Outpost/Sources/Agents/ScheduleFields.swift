import OutpostModel
import OutpostTransport
import SwiftUI

/// The Schedule tab, as web/src/agents/ScheduleFields.tsx draws it.
struct ScheduleFields: View {
    @Binding var draft: ScheduleDraft
    let state: AgentScheduleState
    let saved: AgentSchedule?
    var now: Date = .now
    var zone: TimeZone = .current
    var offerCompact = false
    /// Wakes to cancel when the editor is saved.
    var removedWakes: [String] = []
    var onRemoveWake: ((String) -> Void)?
    @Environment(\.op) private var c

    private var daily: Bool { draft.kind == .daily }

    var body: some View {
        Section {
            Picker("Repeat", selection: $draft.kind) {
                ForEach(ScheduleKind.allCases, id: \.self) { Text($0.label).tag($0) }
            }
            if draft.kind == .interval {
                IntervalSlider(hours: $draft.hours)
                firstRun
            }
            if daily {
                DatePicker("Time", selection: clock($draft.time, in: dailyZone), displayedComponents: .hourAndMinute)
                    .environment(\.timeZone, dailyZone)
                NavigationLink {
                    TimeZoneList(zone: $draft.zone, local: zone.identifier)
                } label: {
                    LabeledContent("Time zone", value: draft.zone.replacingOccurrences(of: "_", with: " "))
                }
            }
        } footer: {
            if draft.kind == .interval {
                Text("Times in \(zone.identifier.replacingOccurrences(of: "_", with: " ")).")
            } else if let note = nextRun {
                Text(note)
            }
        }
        if draft.kind == .interval {
            IntervalPreview(draft: draft, saved: saved, now: now, zone: zone)
        }
        if draft.kind != .off {
            Section("Assignment") {
                TextField("Assignment", text: $draft.task, prompt: Text("Use the agent’s standing prompt"), axis: .vertical)
                    .lineLimit(4...12)
                    .autocorrectionDisabled()
            }
        }
        if offerCompact, draft.kind != .off {
            Section {
                Toggle(isOn: $draft.compactAfter) {
                    Text("Compact after run")
                    Text("Summarises the chat after each run if it’s over 100K tokens.")
                }
                .tint(c.accent)
            }
        }
        let wakes = Schedules.pendingWakes(state).filter { !removedWakes.contains($0.id) }
        if !wakes.isEmpty { WakeList(wakes: wakes, onRemove: onRemoveWake) }
    }

    // MARK: First run

    private var dailyZone: TimeZone { TimeZone(identifier: draft.zone) ?? zone }

    private var firstRun: some View {
        let calendar = ScheduleCalendar(zone: zone)
        let picked = firstRunDate(calendar)
        let start = min(calendar.calendar.startOfDay(for: now), picked.wrappedValue)
        return DatePicker("First run", selection: picked, in: start..., displayedComponents: [.date, .hourAndMinute])
            .environment(\.timeZone, zone)
    }

    private func firstRunDate(_ calendar: ScheduleCalendar) -> Binding<Date> {
        Binding {
            let day = calendar.date(draft.date) ?? now
            let (h, m) = Self.parts(draft.firstTime)
            return calendar.calendar.date(bySettingHour: h, minute: m, second: 0, of: day) ?? day
        } set: { picked in
            draft.date = calendar.key(picked)
            draft.firstTime = ScheduleCalendar.clock(picked, zone: zone)
        }
    }

    // MARK: Time

    private func clock(_ text: Binding<String>, in zone: TimeZone) -> Binding<Date> {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = zone
        return Binding {
            let (h, m) = Self.parts(text.wrappedValue)
            return calendar.date(bySettingHour: h, minute: m, second: 0, of: now) ?? now
        } set: { picked in
            text.wrappedValue = ScheduleCalendar.clock(picked, zone: zone)
        }
    }

    private static func parts(_ time: String) -> (Int, Int) {
        let parts = (Schedules.clockTime(time) ?? "09:00").split(separator: ":").compactMap { Int($0) }
        return parts.count == 2 ? (parts[0], parts[1]) : (9, 0)
    }

    private var nextRun: String? {
        guard let next = state.nextAt.flatMap(Schedules.instant), case .daily(let time, let savedZone, _) = saved, daily,
              Schedules.clockTime(draft.time) == time, draft.zone == savedZone else { return nil }
        return "Next run · \(ScheduleCalendar.moment(next))"
    }
}

/// Pending wakes, soonest first; one with an id can be removed.
private struct WakeList: View {
    let wakes: [AgentWake]
    let onRemove: ((String) -> Void)?

    var body: some View {
        Section("Wakes") {
            ForEach(wakes, id: \.self) { wake in
                let moment = Schedules.instant(wake.at).map(ScheduleCalendar.moment) ?? wake.at
                VStack(alignment: .leading, spacing: 2) {
                    Text(moment).font(.footnote).foregroundStyle(.secondary)
                    if let message = wake.message, !message.isEmpty { Text(message).lineLimit(3) }
                }
                .swipeActions {
                    if !wake.id.isEmpty, let onRemove {
                        Button("Remove", role: .destructive) { onRemove(wake.id) }
                    }
                }
                .accessibilityElement(children: .combine)
                .accessibilityActions {
                    if !wake.id.isEmpty, let onRemove { Button("Remove wake at \(moment)") { onRemove(wake.id) } }
                }
            }
        }
    }
}

/// Whole hours; a saved interval beyond a day widens the range to keep it.
struct IntervalSlider: View {
    @Binding var hours: String
    @Environment(\.op) private var c

    private var value: Int { max(1, Int(hours) ?? 6) }
    private var label: String { value == 1 ? "1 hour" : "\(value) hours" }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            LabeledContent("Interval", value: label).monospacedDigit()
            Slider(value: Binding(get: { Double(value) }, set: { hours = String(Int($0.rounded())) }),
                   in: 1...Double(max(24, value)), step: 1)
                .tint(c.accent)
                .accessibilityLabel("Interval")
                .accessibilityValue(label)
        }
    }
}

/// The next three runs, or why the draft has none.
struct IntervalPreview: View {
    let draft: ScheduleDraft
    let saved: AgentSchedule?
    let now: Date
    let zone: TimeZone
    @Environment(\.op) private var c

    var body: some View {
        switch runs {
        case .success(let runs):
            Section("Upcoming runs") {
                ForEach(Array(runs.enumerated()), id: \.offset) { _, at in
                    LabeledContent(at.formatted(Date.FormatStyle(timeZone: zone).weekday(.abbreviated).month(.abbreviated).day()),
                                   value: ScheduleCalendar.clock(at, zone: zone))
                        .monospacedDigit()
                }
            }
        case .failure(let problem):
            Section { Text(problem.message).foregroundStyle(c.danger) }
        }
    }

    private var runs: Result<[Date], ScheduleProblem> {
        do {
            let change = try Schedules.change(draft, saved: saved, now: now, timeZone: zone)
            let schedule: AgentSchedule? = if case .set(let s) = change { s } else { saved }
            guard case .interval(let at, let hours, _) = schedule else { return .success([]) }
            return .success(Schedules.upcomingRuns(at: at, hours: hours, now: now))
        } catch {
            return .failure(error)
        }
    }
}

/// Day keys and labels in the device's zone, Monday first as on the web.
struct ScheduleCalendar {
    let calendar: Calendar
    let zone: TimeZone

    init(zone: TimeZone) {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = zone
        calendar.firstWeekday = 2
        self.calendar = calendar
        self.zone = zone
    }

    func key(_ date: Date) -> String { String(Schedules.localStamp(date, zone).prefix(10)) }

    func adding(days: Int, to date: Date) -> Date { calendar.date(byAdding: .day, value: days, to: date) ?? date }

    func date(_ key: String) -> Date? {
        let parts = key.split(separator: "-").compactMap { Int($0) }
        guard parts.count == 3 else { return nil }
        return calendar.date(from: DateComponents(year: parts[0], month: parts[1], day: parts[2], hour: 12))
    }

    func label(_ key: String, now: Date) -> String {
        guard let day = date(key) else { return key }
        var style = Date.FormatStyle(timeZone: zone).weekday(.abbreviated).day().month(.abbreviated)
        if calendar.component(.year, from: day) != calendar.component(.year, from: now) { style = style.year() }
        return day.formatted(style)
    }

    static func clock(_ date: Date, zone: TimeZone) -> String { String(Schedules.localStamp(date, zone).suffix(5)) }

    /// `Dec 2, 9:00 AM GMT`: the device's zone, as the web's toLocaleString.
    static func moment(_ date: Date) -> String {
        date.formatted(Date.FormatStyle().month(.abbreviated).day().hour().minute().timeZone(.specificName(.short)))
    }
}

struct TimeZoneList: View {
    @Binding var zone: String
    let local: String
    @State private var search = ""
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    private var zones: [String] {
        var seen = Set<String>()
        let all = ([zone, local, "UTC"] + TimeZone.knownTimeZoneIdentifiers).filter { seen.insert($0).inserted }
        guard !search.isEmpty else { return all }
        return all.filter { $0.localizedCaseInsensitiveContains(search.replacingOccurrences(of: " ", with: "_")) }
    }

    var body: some View {
        List(zones, id: \.self) { id in
            Button {
                zone = id
                dismiss()
            } label: {
                HStack {
                    Text(id.replacingOccurrences(of: "_", with: " ")).opFont(.footnote).foregroundStyle(c.foreground)
                    Spacer()
                    if id == zone { OPIcon.check.view(size: 12).foregroundStyle(c.accent) }
                }
            }
            .listRowBackground(c.background)
            .accessibilityAddTraits(id == zone ? .isSelected : [])
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .background(c.background)
        .searchable(text: $search, placement: .navigationBarDrawer(displayMode: .always))
        .navigationTitle("Time zone")
        .navigationBarTitleDisplayMode(.inline)
    }
}
