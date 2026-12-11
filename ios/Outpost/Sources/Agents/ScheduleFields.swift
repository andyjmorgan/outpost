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
    @State private var choosingDate = false
    @State private var choosingZone = false
    @FocusState private var timeFocused: Bool
    @Environment(\.op) private var c

    private var daily: Bool { draft.kind == .daily }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            AgentLine(label: "Repeat") {
                Menu {
                    Picker("Repeat", selection: $draft.kind) {
                        ForEach(ScheduleKind.allCases, id: \.self) { Text($0.label).tag($0) }
                    }
                    .pickerStyle(.inline)
                } label: {
                    AgentMenuValue(text: draft.kind.label)
                }
                .accessibilityLabel("Repeat")
            }
            if draft.kind == .interval {
                AgentHairline()
                AgentLine(label: "Interval") { IntervalStepper(hours: $draft.hours) }
            }
            if draft.kind == .interval {
                AgentHairline()
                firstRun
            }
            if draft.kind != .off {
                AgentHairline()
                AgentLine(label: "Time") { timeField }
            }
            if daily {
                AgentHairline()
                AgentLine(label: "Time zone") {
                    Button { choosingZone = true } label: {
                        HStack(spacing: 4) {
                            Text(draft.zone).opFont(.footnoteMedium).foregroundStyle(c.foreground).lineLimit(1)
                            OPIcon.chevronRight.view(size: 11).foregroundStyle(c.faintForeground)
                        }
                        .contentShape(Rectangle().inset(by: -8))
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Time zone")
                    .accessibilityValue(draft.zone)
                }
            }
            if draft.kind == .interval {
                AgentHairline()
                IntervalPreview(draft: draft, saved: saved, now: now, zone: zone)
            }
            if draft.kind != .off {
                AgentHairline()
                VStack(alignment: .leading, spacing: 6) {
                    Text("Assignment").opFont(.footnoteMedium).foregroundStyle(c.foreground)
                    AgentTextArea(placeholder: "Use the agent’s standing prompt", text: $draft.task)
                        .accessibilityLabel("Assignment")
                }
                .padding(.top, 12)
            }
            if offerCompact, draft.kind != .off {
                AgentHairline().padding(.top, 12)
                Button { draft.compactAfter.toggle() } label: {
                    AgentLine(label: "Compact after run", hint: "Summarises the chat after each run if it’s over 100K tokens.") {
                        OutlineSwitch(isOn: draft.compactAfter)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityRepresentation { Toggle("Compact after run", isOn: $draft.compactAfter) }
                .sensoryFeedback(.selection, trigger: draft.compactAfter)
            }
            notes.padding(.top, 12)
            let wakes = Schedules.pendingWakes(state).filter { !removedWakes.contains($0.id) }
            if !wakes.isEmpty { WakeList(wakes: wakes, onRemove: onRemoveWake).padding(.top, 12) }
        }
        .sheet(isPresented: $choosingDate) {
            ScheduleMonthSheet(date: $draft.date, now: now, zone: zone)
        }
        .navigationDestination(isPresented: $choosingZone) {
            TimeZoneList(zone: $draft.zone, local: zone.identifier)
        }
        .onChange(of: timeFocused) { _, focused in if !focused { normalizeTime() } }
    }

    // MARK: First run

    private var firstRun: some View {
        let calendar = ScheduleCalendar(zone: zone)
        let today = calendar.key(now)
        let tomorrow = calendar.key(calendar.adding(days: 1, to: now))
        let custom = draft.date != today && draft.date != tomorrow
        return VStack(alignment: .leading, spacing: 8) {
            AgentLine(label: "First run") {
                Text(calendar.label(draft.date, now: now)).opFont(.footnoteMedium).foregroundStyle(c.foreground)
            }
            HStack(spacing: 6) {
                DateChoice(title: "Today", selected: draft.date == today) { draft.date = today }
                DateChoice(title: "Tomorrow", selected: draft.date == tomorrow) { draft.date = tomorrow }
                DateChoice(title: "Date…", icon: "calendar", selected: custom) { choosingDate = true }
            }
            .accessibilityElement(children: .contain)
            .accessibilityLabel("First run date")
            .padding(.bottom, 10)
        }
    }

    // MARK: Time

    private var timeField: some View {
        HStack(spacing: 8) {
            if !daily { Text(zone.identifier).opFont(.caption).foregroundStyle(c.faintForeground).lineLimit(1) }
            HStack(spacing: 6) {
                OPIcon.clock.view(size: 12).foregroundStyle(c.mutedForeground)
                TextField("", text: daily ? $draft.time : $draft.firstTime)
                    .opFont(.mono).monospacedDigit()
                    .foregroundStyle(c.foreground)
                    .textInputAutocapitalization(.never).autocorrectionDisabled()
                    .keyboardType(.numbersAndPunctuation)
                    .focused($timeFocused)
                    .submitLabel(.done)
                    .onSubmit(normalizeTime)
                    .frame(width: 64)
                    .accessibilityLabel("Time")
            }
            .padding(.horizontal, 8)
            .frame(height: 32)
            .opBorder(timeFocused ? c.accent : c.border, radius: OPRadius.md)
            .contentShape(Rectangle())
            .onTapGesture { timeFocused = true }
        }
    }

    private func normalizeTime() {
        if daily {
            if let t = Schedules.clockTime(draft.time) { draft.time = t }
        } else if let t = Schedules.clockTime(draft.firstTime) {
            draft.firstTime = t
        }
    }

    // MARK: Notes

    @ViewBuilder private var notes: some View {
        VStack(alignment: .leading, spacing: 4) {
            if let next = state.nextAt.flatMap(Schedules.instant), case .daily(let time, let savedZone, _) = saved, daily,
               Schedules.clockTime(draft.time) == time, draft.zone == savedZone {
                Text("Next run · \(ScheduleCalendar.moment(next))")
            }
        }
        .opFont(.caption)
        .foregroundStyle(c.mutedForeground)
    }
}

/// Pending wakes, soonest first; one with an id can be removed.
private struct WakeList: View {
    let wakes: [AgentWake]
    let onRemove: ((String) -> Void)?
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Wakes").opFont(.footnoteMedium).foregroundStyle(c.foreground)
            VStack(spacing: 0) {
                ForEach(wakes, id: \.self) { wake in
                    if wake != wakes.first { AgentHairline() }
                    row(wake)
                }
            }
            .opBorder(c.border, radius: OPRadius.md)
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Wakes")
        }
    }

    private func row(_ wake: AgentWake) -> some View {
        let moment = Schedules.instant(wake.at).map(ScheduleCalendar.moment) ?? wake.at
        return HStack(alignment: .top, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(moment).opFont(.footnote).foregroundStyle(c.mutedForeground)
                if let message = wake.message, !message.isEmpty {
                    Text(message).opFont(.callout).foregroundStyle(c.foreground).lineLimit(3)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            if !wake.id.isEmpty, let onRemove {
                Button { onRemove(wake.id) } label: {
                    OPIcon.x.view(size: 11).foregroundStyle(c.mutedForeground)
                        .frame(width: 24, height: 24).contentShape(Rectangle().inset(by: -6))
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Remove wake at \(moment)")
            }
        }
        .padding(.leading, 10).padding(.trailing, 4).padding(.vertical, 8)
    }
}

/// Today / Tomorrow / Date…: outlined, the chosen one in accent.
private struct DateChoice: View {
    let title: String
    var icon: String?
    let selected: Bool
    let action: () -> Void
    @Environment(\.op) private var c

    var body: some View {
        Button(action: action) {
            HStack(spacing: 4) {
                if selected { Image(systemName: "checkmark").font(.system(size: 10, weight: .semibold)) }
                else if let icon { Image(systemName: icon).font(.system(size: 11)) }
                Text(title).opFont(.footnoteMedium).lineLimit(1)
            }
            .foregroundStyle(selected ? c.foreground : c.mutedForeground)
            .frame(maxWidth: .infinity, minHeight: 32)
            .background(selected ? c.accentSubtle : .clear, in: RoundedRectangle(cornerRadius: OPRadius.md))
            .opBorder(selected ? c.accent : c.border, radius: OPRadius.md)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

struct IntervalStepper: View {
    @Binding var hours: String
    @FocusState private var focused: Bool
    @Environment(\.op) private var c

    private var value: Int? { Int(hours) }

    var body: some View {
        HStack(spacing: 8) {
            HStack(spacing: 0) {
                step("minus", label: "Fewer hours", by: -1).disabled((value ?? 0) <= 1)
                TextField("", text: $hours)
                    .opFont(.mono).monospacedDigit().multilineTextAlignment(.center)
                    .keyboardType(.numberPad)
                    .focused($focused)
                    .frame(width: 44, height: 32)
                    .overlay(alignment: .leading) { Rectangle().fill(c.border).frame(width: 1) }
                    .overlay(alignment: .trailing) { Rectangle().fill(c.border).frame(width: 1) }
                    .accessibilityLabel("Interval in hours")
                step("plus", label: "More hours", by: 1)
            }
            .opBorder(focused ? c.accent : c.border, radius: OPRadius.md)
            Text(value == 1 ? "hour" : "hours").opFont(.footnote).foregroundStyle(c.mutedForeground)
        }
    }

    private func step(_ symbol: String, label: String, by amount: Int) -> some View {
        Button { hours = String(max(1, (value ?? 0) + amount)) } label: {
            Image(systemName: symbol).font(.system(size: 11, weight: .medium)).foregroundStyle(c.foreground)
                .frame(width: 32, height: 32).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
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
        VStack(alignment: .leading, spacing: 8) {
            switch runs {
            case .success(let runs):
                Text("Upcoming runs").opFont(.footnoteMedium).foregroundStyle(c.foreground)
                HStack(spacing: 0) {
                    ForEach(Array(runs.enumerated()), id: \.offset) { index, at in
                        if index > 0 { Rectangle().fill(c.border).frame(width: 1, height: 34).padding(.horizontal, 10) }
                        VStack(alignment: .leading, spacing: 0) {
                            Text(at.formatted(Date.FormatStyle(timeZone: zone).weekday(.abbreviated).month(.abbreviated).day()))
                                .opFont(.caption).foregroundStyle(c.mutedForeground).lineLimit(1)
                            Text(ScheduleCalendar.clock(at, zone: zone)).opFont(.mono).monospacedDigit().foregroundStyle(c.foreground)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .accessibilityElement(children: .combine)
                    }
                }
                .accessibilityElement(children: .contain)
                .accessibilityLabel("Upcoming runs")
            case .failure(let problem):
                Text(problem.message).opFont(.caption).foregroundStyle(c.danger)
            }
        }
        .padding(.vertical, 10)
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

struct ScheduleMonthSheet: View {
    @Binding var date: String
    let now: Date
    let zone: TimeZone
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    var body: some View {
        NavigationStack {
            ScheduleMonthGrid(date: $date, now: now, zone: zone) { dismiss() }
                .padding(16)
                .frame(maxHeight: .infinity, alignment: .top)
                .background(c.background)
                .navigationTitle("Choose a date")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button { dismiss() } label: { OPIcon.x.view(size: 14).foregroundStyle(c.mutedForeground) }.accessibilityLabel("Cancel") }
                }
        }
        .presentationDetents([.medium])
    }
}

/// A month of days; past days are off, today is underlined.
struct ScheduleMonthGrid: View {
    @Binding var date: String
    let now: Date
    let zone: TimeZone
    var onPick: () -> Void = {}
    @State private var month: Date?
    @Environment(\.op) private var c

    var body: some View {
        let cal = ScheduleCalendar(zone: zone)
        let today = cal.key(now)
        let startOfToday = cal.calendar.startOfDay(for: now)
        let shown = month ?? Self.start(of: max(cal.date(date) ?? now, now), cal.calendar)
        let days = cal.calendar.range(of: .day, in: .month, for: shown).map { Array($0) } ?? []
        let lead = (cal.calendar.component(.weekday, from: shown) + 5) % 7
        VStack(spacing: 8) {
            HStack {
                Text(shown.formatted(Date.FormatStyle(timeZone: zone).month(.wide).year()))
                    .opFont(.bodyMedium).foregroundStyle(c.foreground)
                    .accessibilityAddTraits(.updatesFrequently)
                Spacer()
                Button { month = cal.calendar.date(byAdding: .month, value: -1, to: shown) } label: {
                    OPIcon.chevronLeft.view(size: 12).frame(width: 32, height: 32)
                }
                .opStyle(.ghost, size: .icon)
                .disabled(shown <= Self.start(of: now, cal.calendar))
                .accessibilityLabel("Previous month")
                Button { month = cal.calendar.date(byAdding: .month, value: 1, to: shown) } label: {
                    OPIcon.chevronRight.view(size: 12).frame(width: 32, height: 32)
                }
                .opStyle(.ghost, size: .icon)
                .accessibilityLabel("Next month")
            }
            LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 2), count: 7), spacing: 2) {
                ForEach(Self.weekdays(cal.calendar), id: \.self) { name in
                    Text(name).opFont(.caption).foregroundStyle(c.mutedForeground).padding(.bottom, 4)
                }
                ForEach(-lead..<0, id: \.self) { _ in Color.clear.frame(height: 36) }
                ForEach(days, id: \.self) { n in
                    let day = cal.calendar.date(byAdding: .day, value: n - 1, to: shown) ?? shown
                    let key = cal.key(day)
                    let selected = key == date
                    Button {
                        date = key
                        onPick()
                    } label: {
                        Text("\(n)").opFont(.callout).monospacedDigit()
                            .underline(key == today)
                            .foregroundStyle(c.foreground)
                            .frame(maxWidth: .infinity, minHeight: 36)
                            .background(selected ? c.accentSubtle : .clear, in: RoundedRectangle(cornerRadius: OPRadius.md))
                            .opBorder(selected ? c.accent : .clear, radius: OPRadius.md)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(day < startOfToday)
                    .opacity(day < startOfToday ? 0.35 : 1)
                    .accessibilityLabel(day.formatted(Date.FormatStyle(date: .complete, time: .omitted, timeZone: zone)))
                    .accessibilityAddTraits(selected ? .isSelected : [])
                }
            }
        }
    }

    private static func start(of date: Date, _ calendar: Calendar) -> Date {
        calendar.date(from: calendar.dateComponents([.year, .month], from: date)) ?? date
    }

    private static func weekdays(_ calendar: Calendar) -> [String] {
        let names = calendar.shortStandaloneWeekdaySymbols
        return Array(names[1...]) + [names[0]]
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
