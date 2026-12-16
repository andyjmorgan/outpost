import Foundation
import OutpostModel
import OutpostTransport
import SwiftUI

struct NamedSchedulesBackend: Sendable {
    var list: @Sendable (String, String) async throws -> [NamedSchedule]
    var wakes: @Sendable (String, String) async throws -> [AgentWake]
    var create: @Sendable (String, ScheduleMutationParams) async throws -> NamedSchedule
    var update: @Sendable (String, ScheduleMutationParams) async throws -> NamedSchedule
    var remove: @Sendable (String, ScheduleMutationParams) async throws -> Void
    var history: @Sendable (String, ScheduleRunsParams) async throws -> ScheduleRunsResult
    var cancel: @Sendable (String, ScheduleRunsParams) async throws -> ScheduleRunsResult

    static func live(_ manager: ConnectionManager) -> Self {
        Self(list: { try await manager.connect($0).call(HostMethods.agentsListSchedules, SessionIdParams(sessionId: $1)).schedules },
             wakes: { try await manager.connect($0).call(HostMethods.agentsListWakes, SessionIdParams(sessionId: $1)).wakes },
             create: { try await manager.connect($0).call(HostMethods.agentsCreateSchedule, $1) },
             update: { try await manager.connect($0).call(HostMethods.agentsUpdateSchedule, $1) },
             remove: { _ = try await manager.connect($0).call(HostMethods.agentsDeleteSchedule, $1) },
             history: { try await manager.connect($0).call(HostMethods.agentsListScheduleRuns, $1) },
             cancel: { try await manager.connect($0).call(HostMethods.agentsCancelScheduleRun, $1) })
    }
}

func namedScheduleSummary(_ spec: NamedScheduleSpec) -> String {
    if spec.kind == "interval" { return "Every \(spec.hours ?? 0) hours" }
    guard ["daily", "weekly"].contains(spec.kind) else { return "Unsupported schedule (\(spec.kind))" }
    let day = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"]
    let prefix = spec.kind == "weekly" ? day[min(6, max(0, spec.day ?? 0))] : "Daily"
    return "\(prefix) \(spec.time ?? "") \(spec.zone ?? "")"
}

struct NamedSchedulesSection: View {
    let backend: NamedSchedulesBackend
    let host: String
    let session: String
    let enabled: Bool
    let compact: Bool
    @State private var rows: [NamedSchedule] = []
    @State private var error: String?
    @Environment(\.op) private var c

    var body: some View {
        Section("Schedules") {
            ForEach(rows, id: \.id) { row in
                NavigationLink {
                    NamedScheduleForm(backend: backend, host: host, session: session, saved: row, enabled: enabled, compact: compact) { Task { await load() } }
                } label: {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(row.spec.name)
                        Text(namedScheduleSummary(row.spec) + (row.spec.paused == true ? " · Paused" : "")).opFont(.caption).foregroundStyle(c.mutedForeground)
                    }
                }
            }
            if rows.isEmpty { Text("No schedules").foregroundStyle(c.mutedForeground) }
            if enabled {
                NavigationLink("Add schedule") {
                    NamedScheduleForm(backend: backend, host: host, session: session, saved: nil, enabled: enabled, compact: compact) { Task { await load() } }
                }
            }
            NavigationLink("Recent runs") { NamedScheduleHistory(backend: backend, host: host, session: session, scheduleID: nil) }
        }
        .task { await load() }
        if let error { Section { Text(error).foregroundStyle(c.danger) } }
        if !enabled { Section { Text("Enable Named schedules in Preferences → Labs to add or edit. Existing schedules continue.").foregroundStyle(c.mutedForeground) } }

    }
    private func load() async {
        do { rows = try await backend.list(host, session); error = nil }
        catch { self.error = AgentsBackend.refusal(error) }
    }
}

struct NamedScheduleForm: View {
    let backend: NamedSchedulesBackend
    let host: String
    let session: String
    let saved: NamedSchedule?
    let enabled: Bool
    let compact: Bool
    let onSaved: () -> Void
    @State private var spec: NamedScheduleSpec
    @State private var first: Date
    @State private var busy = false
    @State private var error: String?
    @State private var discard = false
    @State private var remove = false
    @State private var requestID = UUID().uuidString
    @State private var requestBody = ""
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    init(backend: NamedSchedulesBackend, host: String, session: String, saved: NamedSchedule?, enabled: Bool, compact: Bool, onSaved: @escaping () -> Void) {
        self.backend = backend; self.host = host; self.session = session; self.saved = saved; self.enabled = enabled; self.compact = compact; self.onSaved = onSaved
        _spec = State(initialValue: saved?.spec ?? NamedScheduleSpec(kind: "daily", time: "09:00", zone: TimeZone.current.identifier, name: "Schedule", whenDue: "wait"))
        _first = State(initialValue: saved?.spec.at.flatMap(Schedules.instant) ?? .now.addingTimeInterval(600))
    }
    private var dirty: Bool { saved == nil || spec != saved?.spec || (spec.kind == "interval" && Schedules.isoString(first) != saved?.spec.at) }
    private var known: Bool { ["daily", "weekly", "interval"].contains(spec.kind) && ["wait", "skip"].contains(spec.whenDue) }
    private func text(_ key: WritableKeyPath<NamedScheduleSpec, String?>, fallback: String = "") -> Binding<String> {
        Binding(get: { spec[keyPath: key] ?? fallback }, set: { spec[keyPath: key] = $0 })
    }
    private func flag(_ key: WritableKeyPath<NamedScheduleSpec, Bool?>) -> Binding<Bool> {
        Binding(get: { spec[keyPath: key] == true }, set: { spec[keyPath: key] = $0 })
    }
    private var clock: Binding<Date> {
        let zone = TimeZone(identifier: spec.zone ?? "UTC") ?? .gmt
        var calendar = Calendar(identifier: .gregorian); calendar.timeZone = zone
        return Binding(get: {
            let parts = (spec.time ?? "09:00").split(separator: ":").compactMap { Int($0) }
            return calendar.date(bySettingHour: parts.first ?? 9, minute: parts.last ?? 0, second: 0, of: .now) ?? .now
        }, set: { spec.time = ScheduleCalendar.clock($0, zone: zone) })
    }
    var body: some View {
        Form {
            Section {
                TextField("Name", text: $spec.name)
                Picker("Repeat", selection: $spec.kind) { Text("Every day").tag("daily"); Text("Every week").tag("weekly"); Text("Every X hours").tag("interval") }
                if spec.kind == "weekly" {
                    Picker("Day", selection: Binding(get: { spec.day ?? 0 }, set: { spec.day = $0 })) {
                        ForEach(Array(["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"].enumerated()), id: \.offset) { day in Text(day.element).tag(day.offset) }
                    }
                }
                if spec.kind == "interval" {
                    TextField("Hours", value: Binding(get: { spec.hours ?? 6 }, set: { spec.hours = $0 }), format: .number).keyboardType(.numberPad)
                    DatePicker("First run", selection: $first)
                } else {
                    DatePicker("Time", selection: clock, displayedComponents: .hourAndMinute).environment(\.timeZone, TimeZone(identifier: spec.zone ?? "UTC") ?? .gmt)
                    NavigationLink { TimeZoneList(zone: text(\.zone, fallback: "UTC"), local: TimeZone.current.identifier) } label: { LabeledContent("Time zone", value: spec.zone ?? "UTC") }
                }
                Picker("When due", selection: $spec.whenDue) { Text("Wait").tag("wait"); Text("Skip if busy").tag("skip") }
                Toggle("Enabled", isOn: Binding(get: { spec.paused != true }, set: { spec.paused = !$0 }))
                if compact { Toggle("Compact after run", isOn: flag(\.compactAfter)) }
            }.disabled(!enabled || !known)
            Section("Assignment") { TextField("Use standing instructions", text: text(\.task), axis: .vertical).lineLimit(4...12).disabled(!enabled || !known) }
            if let saved {
                Section {
                    if let next = saved.nextAt.flatMap(Schedules.instant) { LabeledContent("Next run", value: ScheduleCalendar.moment(next)) }
                    NavigationLink("Run history") { NamedScheduleHistory(backend: backend, host: host, session: session, scheduleID: saved.id) }
                    Button("Remove schedule", role: .destructive) { remove = true }
                }
            }
            if !known { Section { Text("Update this app to edit this schedule.").foregroundStyle(c.mutedForeground) } }
            if let error { Section { Text(error).foregroundStyle(c.danger).accessibilityAddTraits(.updatesFrequently) } }
        }
        .disabled(busy).outpostForm(c).scrollDismissesKeyboard(.interactively)
        .navigationTitle(saved?.spec.name ?? "Add schedule").navigationBarTitleDisplayMode(.inline)
        .navigationBarBackButtonHidden().interactiveDismissDisabled(dirty || busy)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dirty ? (discard = true) : dismiss() }.disabled(busy) }
            ToolbarItem(placement: .confirmationAction) { Button("Save") { Task { await save() } }.disabled(busy || !dirty || !enabled || !known || spec.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty) }
        }
        .confirmationDialog("Discard schedule changes?", isPresented: $discard, titleVisibility: .visible) { Button("Discard", role: .destructive) { dismiss() }; Button("Keep editing", role: .cancel) {} }
        .confirmationDialog("Remove this schedule?", isPresented: $remove, titleVisibility: .visible) {
            Button("Remove", role: .destructive) { Task { await delete() } }; Button("Keep", role: .cancel) {}
        } message: { Text("Future and queued runs are cancelled. Running work continues. History is kept.") }
    }
    private func key(_ body: String) -> String { if requestBody != body { requestBody = body; requestID = UUID().uuidString }; return requestID }
    private func save() async {
        busy = true; defer { busy = false }
        var value = spec
        value.name = value.name.trimmingCharacters(in: .whitespacesAndNewlines)
        if value.kind == "interval" { value.at = Schedules.isoString(first); value.hours = value.hours ?? 6; value.time = ""; value.zone = ""; value.day = 0 }
        else { value.at = ""; value.hours = 0; if value.kind != "weekly" { value.day = 0 } }
        do {
            let encoder = JSONEncoder(); encoder.outputFormatting = .sortedKeys
            let data = try encoder.encode(value)
            let request = key(String(decoding: data, as: UTF8.self))
            if let saved {
                let patch = try JSONDecoder().decode(NamedSchedulePatch.self, from: data)
                _ = try await backend.update(host, ScheduleMutationParams(sessionId: session, id: saved.id, revision: saved.revision, requestId: request, patch: patch))
            } else { _ = try await backend.create(host, ScheduleMutationParams(sessionId: session, requestId: request, spec: value)) }
            onSaved(); dismiss()
        } catch { self.error = AgentsBackend.refusal(error) }
    }
    private func delete() async {
        guard let saved else { return }; busy = true; defer { busy = false }
        do { try await backend.remove(host, ScheduleMutationParams(sessionId: session, id: saved.id, revision: saved.revision, requestId: key("remove"))); onSaved(); dismiss() }
        catch { self.error = AgentsBackend.refusal(error) }
    }
}

struct NamedScheduleHistory: View {
    let backend: NamedSchedulesBackend
    let host: String
    let session: String
    let scheduleID: String?
    @State private var runs: [ScheduleRun] = []
    @State private var before: Int?
    @State private var error: String?
    @State private var busy = false
    @Environment(\.op) private var c
    var body: some View {
        Form {
            if runs.isEmpty { Section { Text("No runs recorded yet. Earlier work is in the conversation.").foregroundStyle(c.mutedForeground) } }
            ForEach(runs, id: \.id) { run in
                Section {
                    NavigationLink {
                        Form {
                            LabeledContent("State", value: run.status)
                            Text(run.reason ?? "")
                            LabeledContent("Due", value: run.dueAt)
                            if let start = run.startedAt { LabeledContent("Started", value: start) }
                            if let end = run.endedAt { LabeledContent("Ended", value: end) }
                            Text(run.spec.task ?? "Standing instructions")
                            if run.turnId != nil, let url = URL(string: "https://dash.agentoutpost.app/agents/\(host)/\(session)") { Link("Conversation", destination: url) }
                        }.outpostForm(c).navigationTitle(run.name)
                    } label: { VStack(alignment: .leading, spacing: 4) { Text("\(run.name) · \(run.status)"); Text(run.dueAt).opFont(.caption).foregroundStyle(c.mutedForeground) } }
                    if run.status == "queued" { Button("Cancel queued run", role: .destructive) { Task { await cancel(run) } } }
                }
            }
            if let before, before > 0 { Button("More") { Task { await load(before) } } }
            if let error { Section { Text(error).foregroundStyle(c.danger) } }
        }.disabled(busy).outpostForm(c).navigationTitle("Run history")
        .task { await load() }.refreshable { await load() }
    }
    private func load(_ cursor: Int? = nil) async {
        busy = true; defer { busy = false }
        do { let page = try await backend.history(host, ScheduleRunsParams(sessionId: session, scheduleId: scheduleID, before: cursor, limit: 25)); runs = cursor == nil ? page.runs : runs + page.runs; before = page.before; error = nil }
        catch { self.error = AgentsBackend.refusal(error) }
    }
    private func cancel(_ run: ScheduleRun) async {
        busy = true
        do { _ = try await backend.cancel(host, ScheduleRunsParams(sessionId: session, id: run.id, revision: run.revision)); await load() }
        catch { self.error = AgentsBackend.refusal(error) }
        busy = false
    }
}

#if DEBUG
extension NamedSchedulesBackend {
    static var gallery: Self {
        let rows = [NamedSchedule(id: "produce", spec: NamedScheduleSpec(kind: "daily", time: "03:57", zone: "UTC", task: "Prepare the briefing.", compactAfter: true, name: "Produce briefing", whenDue: "wait"), revision: "r1", nextAt: "2026-12-17T03:57:00Z"),
                    NamedSchedule(id: "weekly", spec: NamedScheduleSpec(kind: "weekly", time: "09:00", zone: "UTC", task: "Review seven editions; no deliveries.", paused: true, name: "Weekly review", whenDue: "skip", day: 0), revision: "r2")]
        return Self(list: { _, _ in rows }, wakes: { _, _ in [] },
                    create: { _, p in NamedSchedule(id: "new", spec: p.spec ?? rows[0].spec, revision: "r3") },
                    update: { _, _ in rows[0] }, remove: { _, _ in },
                    history: { _, _ in ScheduleRunsResult(runs: [], before: 0) }, cancel: { _, _ in ScheduleRunsResult(runs: [], before: 0) })
    }
}
#endif
