#if DEBUG
import OutpostModel
import OutpostTransport
import SwiftUI

/// Debug-only: the Agents screens on fixed data, for states that are hard to reach against real machines.
struct AgentsGallery: View {
    @State private var selected = Case.list
    @Environment(\.op) private var c

    enum Case: String, CaseIterable, Identifiable {
        case list = "Agents"
        case empty = "No agents yet"
        case loading = "Loading agents"
        case noHome = "No home machine"
        case offline = "A machine offline"
        case opening = "Opening the editor"
        case create = "Create agent"
        case edit = "Edit agent"
        case folder = "Working folder"
        case refused = "Save refused"
        case named = "Named schedules"
        case daily = "Schedule: every day"
        case interval = "Schedule: every 6 hours"
        case compact = "Schedule: compact after run"
        case wakes = "Wakes"
        case legacyWake = "Wake: older machine"
        case legacyOnce = "Schedule: once, older machine"
        case badInterval = "Schedule: bad interval"
        case scheduleOnly = "Schedule only"
        case deleteRefused = "Delete refused"
        case zones = "Time zones"
        case chat = "Chat title"
        case avatars = "Avatars and status"

        var id: String { rawValue }
    }

    @State private var query = ""

    var body: some View {
        VStack(spacing: 0) {
            Menu {
                Picker("State", selection: $selected) {
                    ForEach(Case.allCases) { Text($0.rawValue).tag($0) }
                }
            } label: {
                HStack(spacing: 4) {
                    Text(selected.rawValue).opFont(.calloutMedium)
                    Image(systemName: "chevron.up.chevron.down").font(.system(size: 9))
                }
                .foregroundStyle(c.foreground)
                .frame(maxWidth: .infinity, minHeight: 36)
            }
            Rectangle().fill(c.border).frame(height: 1)
            AgentsGalleryCase(selected: selected).id(selected)
                .frame(maxHeight: .infinity, alignment: .top)
        }
        .background(c.background)
        .navigationTitle("Agents gallery")
        .navigationBarTitleDisplayMode(.inline)
        .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "Find a control")
        .searchSuggestions {
            ForEach(matches) { found in
                Button(found.rawValue) { selected = found; query = "" }
            }
        }
        .onSubmit(of: .search) { if let first = matches.first { selected = first; query = "" } }
    }

    private var matches: [Case] {
        let words = query.lowercased().split(whereSeparator: \.isWhitespace)
        guard !words.isEmpty else { return [] }
        return Case.allCases.filter { c in words.allSatisfy { c.rawValue.lowercased().contains($0) } }
    }
}

private struct AgentsGalleryCase: View {
    let selected: AgentsGallery.Case
    @State private var list: AgentsModel
    @State private var editor: AgentEditorModel?
    @State private var draft: ScheduleDraft
    @State private var zone = "Europe/Dublin"
    @Environment(\.op) private var c

    init(selected: AgentsGallery.Case) {
        self.selected = selected
        let backend = Fixtures.backend(selected)
        _list = State(initialValue: AgentsModel(backend: backend))
        _editor = State(initialValue: Fixtures.editor(selected, backend: backend))
        _draft = State(initialValue: ScheduleDraft(saved: Fixtures.schedule(selected)))
    }

    var body: some View {
        switch selected {
        case .list, .empty, .loading, .noHome, .offline, .opening, .deleteRefused:
            AgentsList(items: items, loaded: selected != .loading, canCreate: selected != .noHome, offline: selected == .offline,
                       model: list, onOpen: { _ in }, onEdit: { item in
                           list.editor = AgentEditorModel(editing: item, profile: Fixtures.profile(item), revision: "r1",
                                                          schedule: Fixtures.state(.daily), backend: list.backend)
                       },
                       onCreate: { list.create(machines: Fixtures.machines, mode: "ask", defaultModels: ["claude": "opus"]) },
                       onMachines: {}, onCreated: { _, _ in })
                .task {
                    if selected == .opening, let first = items.first { _ = await list.edit(first, session: Fixtures.session(first)) }
                    if selected == .deleteRefused, let first = items.first { list.confirming = first }
                }
        case .create, .edit, .folder, .refused, .daily, .interval, .compact, .wakes, .legacyWake, .legacyOnce, .badInterval, .scheduleOnly:
            VStack(spacing: 16) {
                if let editor { ScheduleSummary(editor: editor) }
                Button("Open editor") { editor = Fixtures.editor(selected, backend: list.backend) }
                    .opStyle(.outline, size: .small)
            }
            .padding(16)
            .sheet(item: $editor) { model in
                AgentEditorSheet(model: model, onDeleted: {}, onCreated: { _, _ in })
            }
        case .named:
            Form { NamedSchedulesSection(backend: .gallery, host: "gallery", session: "briefing", enabled: true, compact: true) }.outpostForm(c)
        case .zones:
            TimeZoneList(zone: $zone, local: TimeZone.current.identifier)
        case .chat:
            VStack(alignment: .leading, spacing: 16) {
                NamedAgentTitle(name: "Navi", job: "Release coordinator", machine: "Studio Mac")
                NamedAgentTitle(name: "Cleanup", job: "Worktree maintenance", machine: "Build box", harness: "codex", working: true)
                NamedAgentTitle(name: "An agent with a very long name that cannot fit", job: "A job description that runs on and on",
                                machine: "A machine with a long hostname.local")
                NamedAgentTitle(name: "Scout", job: "", machine: "Studio Mac", centred: true)
            }
            .padding(16)
        case .avatars:
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    HStack(spacing: 16) {
                        OPAgentIcon(name: "Navi", url: nil, side: 18)
                        OPAgentIcon(name: "🚀 Rocket", url: nil, side: 18)
                        OPAgentIcon(name: "élan", url: nil, side: 18)
                        OPAgentIcon(name: "Broken", url: URL(string: "https://invalid.example/icon.png"), side: 18)
                        OPAgentIcon(name: "Plain", url: URL(string: "http://example.com/icon.png"), side: 18)
                        OPAgentIcon(name: "Navi", url: nil, side: 12)
                        OPAgentIcon(name: "Navi", url: nil, side: 16)
                    }
                    OPPlainList(inset: 72) {
                        ForEach(Fixtures.statuses) { AgentRowView(item: $0) }
                    }
                    .padding(.horizontal, -16)
                }
                .padding(16)
            }
        }
    }

    private var items: [AgentListItem] {
        switch selected {
        case .empty, .loading, .noHome: []
        case .offline: Array(Fixtures.items.prefix(2))
        default: Fixtures.items
        }
    }
}

/// What the gallery's editor would send, so a save can be checked without a machine.
private struct ScheduleSummary: View {
    let editor: AgentEditorModel
    @Environment(\.op) private var c

    var body: some View {
        let text: String = {
            guard editor.schedule != nil else { return "No schedule part" }
            let removed = editor.removedWakes.isEmpty ? "" : " · cancels \(editor.removedWakes.joined(separator: ", "))"
            do {
                return switch try Schedules.change(editor.timing, saved: editor.savedSchedule) {
                case .unchanged: "Schedule unchanged" + removed
                case .cancel: "Cancels the schedule" + removed
                case .set(let s): String(describing: s) + removed
                }
            } catch let problem as ScheduleProblem {
                return problem.message
            } catch {
                return "\(error)"
            }
        }()
        Text(text).opFont(.monoSmall).foregroundStyle(c.mutedForeground).frame(maxWidth: .infinity, alignment: .leading)
    }
}

private enum Fixtures {
    static let machines = [AgentMachine(id: "studio", name: "Studio Mac", agentHome: "/Users/alex"),
                           AgentMachine(id: "build", name: "Build box", agentHome: "/home/build")]

    static let items: [AgentListItem] = [
        AgentListItem(hostId: "studio", sessionId: "navi", name: "Navi", job: "Release coordinator", machine: "Studio Mac",
                      harness: "codex", status: "Idle", tone: .muted),
        AgentListItem(hostId: "build", sessionId: "cleanup", name: "Cleanup", job: "Worktree maintenance", machine: "Build box",
                      harness: "claude", status: "Working", tone: .accent, live: true, background: 2),
        AgentListItem(hostId: "studio", sessionId: "report", name: "Ship Report", job: "Daily shipping report", machine: "Studio Mac",
                      harness: "codex", status: "Approval", tone: .warning),
        AgentListItem(hostId: "studio", sessionId: "scout", name: "Scout", job: "Dependency watch", machine: "Studio Mac",
                      harness: "claude", iconUrl: "https://invalid.example/scout.png", status: "Failed", tone: .danger),
        AgentListItem(hostId: "build", sessionId: "long", name: "A named agent whose name goes on well past the row",
                      job: "Watches every release branch on every machine and writes it all up", machine: "build-box-with-a-long-name.local",
                      harness: "claude", status: "Plan to review", tone: .warning),
        AgentListItem(hostId: "build", sessionId: "view", name: "Viewer", job: "No admin or steer on this machine", machine: "Build box",
                      harness: "codex", status: "Idle", tone: .muted, manageProfile: false, manageSchedule: false, deletable: false),
    ]

    static let statuses: [AgentListItem] = [
        ("Idle", StatusTone.muted, false), ("Starting", .info, true), ("Working", .accent, true), ("Question", .warning, false),
        ("Plan to review", .warning, false), ("Approval", .warning, false), ("Usage limit", .danger, false), ("Failed", .danger, false),
    ].map { label, tone, live in
        AgentListItem(hostId: "studio", sessionId: label, name: label, job: "Status fixture", machine: "Studio Mac",
                      harness: "claude", status: label, tone: tone, live: live)
    }

    static func profile(_ item: AgentListItem) -> AgentProfileForm {
        AgentProfileForm(name: item.name, job: item.job, machine: item.hostId, harness: item.harness, model: "", mode: "ask",
                         iconUrl: item.iconUrl, iconColor: item.iconColor,
                         prompt: "Follow each change through merge. Steer the workers when you can, bring me decisions that need my input, and notify me when the batch ships.\n",
                         effort: "")
    }

    static func schedule(_ c: AgentsGallery.Case) -> AgentSchedule? {
        switch c {
        case .daily, .scheduleOnly, .legacyWake: .daily(time: "09:00", zone: "Europe/Dublin", task: "Write the morning report.")
        case .interval, .badInterval, .wakes, .compact: .interval(at: Schedules.isoString(Date.now.addingTimeInterval(-26 * 3600)), hours: 6, task: "Review")
        default: nil
        }
    }

    static func state(_ c: AgentsGallery.Case) -> AgentScheduleState {
        let next = Schedules.isoString(Date.now.addingTimeInterval(20 * 3600))
        var spec = c == .legacyOnce ? AgentScheduleSpec(kind: "once", at: soon(3 * 3600)) : schedule(c)?.spec
        if c == .compact { spec?.compactAfter = true }
        return AgentScheduleState(schedule: spec, nextAt: spec == nil ? nil : next, revision: "s1", wakes: wakes(c),
                                  wakeAt: c == .legacyWake ? soon(40 * 60) : nil)
    }

    static func wakes(_ c: AgentsGallery.Case) -> [AgentWake] {
        switch c {
        case .daily:
            [AgentWake(id: "w0", at: soon(40 * 60), message: "Check the installer’s macOS run.")]
        case .wakes:
            [
                AgentWake(id: "w1", at: soon(25 * 60),
                          message: "Check whether the installer passed its macOS check, and merge it if it did. If it failed again, read the log, "
                              + "find the flaky step, open an issue with what you found and ping me with a link before you retry anything."),
                AgentWake(id: "w2", at: soon(3 * 3600)),
                AgentWake(id: "w3", at: soon(26 * 3600), message: "Write up the week’s releases."),
            ]
        default: []
        }
    }

    static func soon(_ seconds: TimeInterval) -> String { Schedules.isoString(Date.now.addingTimeInterval(seconds)) }

    @MainActor static func editor(_ c: AgentsGallery.Case, backend: AgentsBackend) -> AgentEditorModel? {
        let navi = items[0]
        switch c {
        case .create:
            return AgentEditorModel(creating: machines, mode: "full-access", defaultModels: ["codex": "gpt-5.4"], backend: backend)
        case .folder:
            var item = navi
            item.agentHome = machines[0].agentHome
            var draft = profile(item)
            draft.cwd = "/Users/alex/projects"
            return AgentEditorModel(editing: item, profile: draft, revision: "r1", schedule: nil, backend: backend)
        case .edit, .refused:
            return AgentEditorModel(editing: navi, profile: profile(navi), revision: "r1", schedule: state(.edit), backend: backend)
        case .daily, .interval, .wakes, .legacyWake, .legacyOnce:
            let model = AgentEditorModel(editing: navi, profile: profile(navi), revision: "r1", schedule: state(c), backend: backend)
            model.tab = .schedule
            return model
        case .compact:
            let model = AgentEditorModel(editing: navi, profile: profile(navi), revision: "r1", schedule: state(c), offerCompact: true, backend: backend)
            model.tab = .schedule
            return model
        case .badInterval:
            let model = AgentEditorModel(editing: navi, profile: profile(navi), revision: "r1", schedule: state(c), backend: backend)
            model.tab = .schedule
            model.timing.hours = "0"
            return model
        case .scheduleOnly:
            var item = navi
            item.manageProfile = false
            item.deletable = false
            return AgentEditorModel(editing: item, profile: nil, revision: nil, schedule: state(c), backend: backend)
        default:
            return nil
        }
    }

    static func session(_ item: AgentListItem) -> Session {
        let json: JSONValue = .object([
            "id": .string(item.sessionId), "harness": .string(item.harness), "cwd": "/Users/me", "mode": "ask", "plan": .bool(false),
            "status": "idle", "backgroundTasks": .array([]), "external": .bool(false), "createdAt": "x", "updatedAt": "x",
            "agent": .object(["job": .string(item.job), "iconUrl": .string(item.iconUrl), "revision": "r1"]),
        ])
        return try! json.decode(Session.self)
    }

    static func backend(_ c: AgentsGallery.Case) -> AgentsBackend {
        let refuses = c == .refused || c == .deleteRefused
        let slow: Duration = c == .opening ? .seconds(3600) : .milliseconds(600)
        return AgentsBackend(
            readDefinition: { _, id in
                try await Task.sleep(for: slow)
                let item = items.first { $0.sessionId == id } ?? items[0]
                return profile(item).params(id: id, revision: "r1")
            },
            readSchedule: { _, _ in
                try await Task.sleep(for: slow)
                return state(.daily)
            },
            saveProfile: { _, _, _, _, _ in
                try await Task.sleep(for: .milliseconds(600))
                if refuses { throw AgentRefusal(text: "the profile changed; reopen the editor to load the latest version") }
                return "r2"
            },
            setSchedule: { _, params in
                try await Task.sleep(for: .milliseconds(400))
                return AgentScheduleState(schedule: params.schedule, revision: "s2", wakes: [])
            },
            cancelWake: { _, _, _ in
                try await Task.sleep(for: .milliseconds(300))
            },
            delete: { _, _ in
                try await Task.sleep(for: .milliseconds(600))
                if refuses { throw AgentRefusal(text: "this agent no longer exists") }
            },
            models: { _, harness in
                try await Task.sleep(for: .milliseconds(300))
                return harness == "codex"
                    ? [CatalogModel(id: "gpt-5.4", label: "GPT-5.4", efforts: ["low", "medium", "high"])]
                    : [CatalogModel(id: "sonnet", label: "Sonnet", efforts: ["low", "high"]), CatalogModel(id: "opus", label: "Opus")]
            },
            listFolder: { host, path, hidden in
                let home = host == "studio" ? "/Users/alex" : "/home/build"
                let names: [String] = switch path {
                case home: ["projects", "docs", ".config"]
                case home + "/projects": ["client", "server"]
                default: []
                }
                return names.filter { hidden || !$0.hasPrefix(".") }.map {
                    FileEntry(name: $0, path: PathText.join(path, $0), isDir: true, isSymlink: false, size: 0, mtime: "")
                }
            },
            recentFolders: { host in
                [host == "studio" ? "/Users/alex/projects/client" : "/home/build/projects/server"]
            }
        )
    }
}
#endif
