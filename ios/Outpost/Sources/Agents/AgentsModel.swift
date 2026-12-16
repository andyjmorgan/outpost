import Foundation
import Observation
import OutpostModel
import OutpostTransport

struct AgentMachine: Identifiable, Hashable, Sendable {
    let id: String
    let name: String
    var gemini = false
    var geminiModes: [SessionMode]? = nil
    var grok = false
    var grokModes: [SessionMode]? = nil
    var openCodeModes: [SessionMode]? = nil
    var piModes: [SessionMode]? = nil
    var agentHome: String? = nil
    var canCreateFolder = false
}

/// The host calls the Agents screens make, as web/src/agents/profiles.ts makes them.
struct AgentsBackend: Sendable {
    var readDefinition: @Sendable (_ hostId: String, _ id: String) async throws -> AgentProfile
    var readSchedule: @Sendable (_ hostId: String, _ id: String) async throws -> AgentScheduleState
    /// Answers the new revision.
    var saveProfile: @Sendable (_ hostId: String, _ id: String, _ form: AgentProfileForm, _ revision: String?, _ effort: String?) async throws -> String?
    var setSchedule: @Sendable (_ hostId: String, _ params: AgentsSetScheduleParams) async throws -> AgentScheduleState
    /// Cancels one pending wake. One that has run or gone already is not an error.
    var cancelWake: @Sendable (_ hostId: String, _ sessionId: String, _ id: String) async throws -> Void
    var delete: @Sendable (_ hostId: String, _ id: String) async throws -> Void
    var models: @Sendable (_ hostId: String, _ harness: String) async throws -> [CatalogModel]
    var listFolder: @Sendable (_ hostId: String, _ path: String, _ hidden: Bool) async throws -> [FileEntry]
    var recentFolders: @Sendable (_ hostId: String) async throws -> [String]
    var createFolder: (@Sendable (_ hostId: String, _ path: String) async throws -> String)?

    var named: NamedSchedulesBackend? = nil

    static func live(_ manager: ConnectionManager) -> AgentsBackend {
        AgentsBackend(
            readDefinition: { hostId, id in
                try await manager.connect(hostId).call(HostMethods.agentsReadDefinition, AgentIdParams(id: id))
            },
            readSchedule: { hostId, id in
                try await manager.connect(hostId).call(HostMethods.agentsGetSchedule, SessionIdParams(sessionId: id))
            },
            saveProfile: { hostId, id, form, revision, effort in
                let saved = try await manager.connect(hostId)
                    .call(HostMethods.agentsSaveProfile, form.params(id: id, revision: revision), timeout: .seconds(30))
                let args = AgentProfileForm.configure(saved: saved, sent: form, effort: effort)
                if !args.isEmpty {
                    _ = try await SessionCommands(sessionId: id) { try await manager.connect(hostId) }.configure(args)
                }
                return saved.agent?.revision
            },
            setSchedule: { hostId, params in
                try await manager.connect(hostId).call(HostMethods.agentsSetSchedule, params, timeout: .seconds(30))
            },
            cancelWake: { hostId, sessionId, id in
                do {
                    _ = try await manager.connect(hostId)
                        .call(HostMethods.agentsSetWake, AgentsSetWakeParams(sessionId: sessionId, cancel: true, id: id), timeout: .seconds(30))
                } catch let error as RpcError where error.code == 404 {}
            },
            delete: { hostId, id in
                _ = try await manager.connect(hostId).call(HostMethods.agentsDelete, AgentIdParams(id: id), timeout: .seconds(30))
            },
            models: { hostId, harness in
                try await manager.connect(hostId)
                    .call(HostMethods.modelsList, HarnessParams(harness: OutpostWire.Harness(rawValue: harness)), timeout: .seconds(60)).models
            },
            listFolder: { hostId, path, hidden in
                try await manager.connect(hostId)
                    .call(HostMethods.filesList, FilesListParams(path: path, includeDotNames: hidden, allowOutsideHome: true)).entries
            },
            recentFolders: { hostId in
                try await manager.connect(hostId)
                    .call(HostMethods.sessionsFolders, SessionsFoldersParams(limit: 5)).folders.map(\.path)
            },
            createFolder: { hostId, path in
                try await manager.connect(hostId).createFolder(path)
            },
            named: .live(manager)
        )
    }

    static func refusal(_ error: Error) -> String {
        switch error {
        case let rpc as RpcError: rpc.message
        case is ChannelClosed: "The machine is not reachable right now."
        case is CallTimedOut: "The machine did not answer."
        case let problem as ScheduleProblem: problem.message
        case let error as LocalizedError: error.errorDescription ?? CloseReason.other("").message
        default: CloseReason.other("").message
        }
    }
}

struct AgentRefusal: LocalizedError {
    let text: String
    var errorDescription: String? { text }
}

/// One row of the Agents list, with what this device may do to it.
struct AgentListItem: Identifiable, Hashable {
    let hostId: String
    let sessionId: String
    var name: String
    var job: String
    var machine: String
    var harness: String
    var iconUrl: String
    var iconColor: String?
    var status: String
    var tone: StatusTone
    var live: Bool
    var background = 0
    var manageProfile = false
    var manageSchedule = false
    var deletable = false
    var canFavorite = false
    var favorite = false
    var gemini = false
    var geminiModes: [SessionMode]? = nil
    var grok = false
    var grokModes: [SessionMode]? = nil
    var openCodeModes: [SessionMode]? = nil
    var compactSchedules = false
    var multiSchedules = false
    var namedSchedulesEnabled = false
    var piModes: [SessionMode]? = nil
    var agentHome: String? = nil
    var canCreateFolder = false

    var id: String { hostId + "/" + sessionId }
    var canEdit: Bool { manageProfile || manageSchedule }
    var iconURL: URL? { URL(string: iconUrl.trimmingCharacters(in: .whitespaces)) }

    init(hostId: String, sessionId: String, name: String, job: String, machine: String, harness: String, iconUrl: String = "", iconColor: String? = nil,
         status: String, tone: StatusTone, live: Bool = false, background: Int = 0,
         manageProfile: Bool = true, manageSchedule: Bool = true, deletable: Bool = true) {
        self.hostId = hostId
        self.sessionId = sessionId
        self.name = name
        self.job = job
        self.machine = machine
        self.harness = harness
        self.iconUrl = iconUrl
        self.iconColor = iconColor
        self.status = status
        self.tone = tone
        self.live = live
        self.background = background
        self.manageProfile = manageProfile
        self.manageSchedule = manageSchedule
        self.deletable = deletable
    }

    init(row: ActivityRow, host: ActivityHost?, favorite: Bool, migration: Bool, namedSchedules: Bool = false) {
        let state = SessionDisplayState(row.session, stale: row.stale)
        self.init(hostId: row.hostId, sessionId: row.session.id, name: row.title, job: row.session.agent?.job ?? "",
                  machine: row.machine, harness: row.session.harness.rawValue, iconUrl: row.session.agent?.iconUrl ?? "", iconColor: row.session.agent?.iconColor,
                  status: state.label, tone: state.tone, live: state.live, background: row.session.backgroundTasks.count,
                  manageProfile: host?.manageAgents ?? false, manageSchedule: host?.manageSchedules == true && row.session.agent?.pendingTimers != true,
                  deletable: host?.deleteAgents ?? false)
        canFavorite = !row.stale && host?.favoriteAgents == true
        self.favorite = favorite
        gemini = host?.gemini ?? false
        geminiModes = host?.geminiModes
        grok = host?.grok ?? false
        grokModes = host?.grokModes
        openCodeModes = host?.openCodeModes
        compactSchedules = host?.compactSchedules ?? false
        multiSchedules = host?.multiSchedules ?? false
        namedSchedulesEnabled = namedSchedules
        piModes = host?.piModes
        agentHome = migration ? host?.agentHome : nil
        canCreateFolder = host?.canCreateFolder == true
    }
}

/// The list's own state: which row is opening, the editor, and a delete asked for from a row.
@MainActor @Observable
final class AgentsModel {
    let backend: AgentsBackend
    private(set) var opening: String?
    var editor: AgentEditorModel?
    var confirming: AgentListItem?
    private(set) var deleting = false
    var deleteFailed: (item: AgentListItem, message: String)?

    init(backend: AgentsBackend) {
        self.backend = backend
    }

    /// Reads what the device may edit, then opens the editor; answers the refusal when a read fails.
    func edit(_ item: AgentListItem, session: Session, tab: AgentEditorModel.Tab? = nil) async -> String? {
        guard opening == nil else { return nil }
        opening = item.id
        defer { opening = nil }
        let backend = backend
        let definition = Task { item.manageProfile ? try await backend.readDefinition(item.hostId, item.sessionId) : nil }
        let schedule = Task { () -> AgentScheduleState? in
            if !item.manageSchedule { return nil }
            if item.multiSchedules { return AgentScheduleState(schedule: nil, revision: "", wakes: []) }
            return try await backend.readSchedule(item.hostId, item.sessionId)
        }
        do {
            let profile = try await definition.value.map { AgentProfileForm(definition: $0, session: session, machine: item.hostId) }
            editor = AgentEditorModel(editing: item, profile: profile, revision: try await definition.value?.revision,
                                      schedule: try await schedule.value, offerCompact: item.compactSchedules, backend: backend)
            if let tab, editor?.tabbed == true { editor?.tab = tab }
            return nil
        } catch {
            return AgentsBackend.refusal(error)
        }
    }

    func create(machines: [AgentMachine], mode: String, defaultModels: [String: String]) {
        editor = AgentEditorModel(creating: machines, mode: mode, defaultModels: defaultModels, backend: backend)
    }

    func delete(_ item: AgentListItem) async -> Bool {
        deleting = true
        defer { deleting = false }
        do {
            try await backend.delete(item.hostId, item.sessionId)
            return true
        } catch {
            deleteFailed = (item, AgentsBackend.refusal(error))
            return false
        }
    }
}

/// The Create agent / Edit agent sheet's draft and its save, as AgentProfileDialog and AgentsPage keep them.
@MainActor @Observable
final class AgentEditorModel: Identifiable {
    enum Tab: String, CaseIterable, Hashable { case profile = "Profile", schedule = "Triggers" }

    enum Outcome: Equatable {
        case failed, closed
        case created(hostId: String, sessionId: String)
    }

    let id: String
    let creating: Bool
    let machines: [AgentMachine]
    let deletable: Bool
    let agentName: String
    private let backend: AgentsBackend
    private let defaultModels: [String: String]
    private var blank: AgentProfileForm

    private(set) var original: AgentProfileForm?
    private var revision: String?
    var draft: AgentProfileForm
    let schedule: AgentScheduleState?
    let savedSchedule: AgentSchedule?
    /// Offer Compact after run: the machine keeps the setting.
    let offerCompact: Bool
    let namedBackend: NamedSchedulesBackend?
    let namedSchedulesEnabled: Bool
    let initialTiming: ScheduleDraft
    var timing: ScheduleDraft
    /// Ids of pending wakes to cancel on save.
    var removedWakes: [String] = []
    var tab: Tab
    private(set) var models: [CatalogModel]?
    private(set) var recentFolders: [String] = []
    private var modelsKey = ""
    private(set) var saving = false
    private(set) var deleting = false
    var error: String?

    init(creating machines: [AgentMachine], mode: String, defaultModels: [String: String], backend: AgentsBackend) {
        id = UUID().uuidString.lowercased()
        creating = true
        self.machines = machines
        deletable = false
        agentName = ""
        self.backend = backend
        self.defaultModels = defaultModels
        let blank = AgentProfileForm(machine: machines.first?.id ?? "", harness: "codex", mode: mode == "plan" ? "full-access" : mode)
        self.blank = blank
        draft = blank
        schedule = nil
        savedSchedule = nil
        offerCompact = false
        namedBackend = nil
        namedSchedulesEnabled = false
        initialTiming = ScheduleDraft(saved: nil)
        timing = initialTiming
        tab = .profile
    }

    init(editing item: AgentListItem, profile: AgentProfileForm?, revision: String?, schedule: AgentScheduleState?,
         offerCompact: Bool = false, backend: AgentsBackend, now: Date = .now) {
        id = item.sessionId
        creating = false
        machines = [AgentMachine(id: item.hostId, name: item.machine, gemini: item.gemini, geminiModes: item.geminiModes,
                                  grok: item.grok, grokModes: item.grokModes, openCodeModes: item.openCodeModes, piModes: item.piModes,
                                  agentHome: item.agentHome, canCreateFolder: item.canCreateFolder)]
        deletable = item.deletable
        agentName = profile?.name ?? item.name
        self.backend = backend
        defaultModels = [:]
        let form = profile ?? AgentProfileForm(name: item.name, job: item.job, machine: item.hostId, harness: item.harness)
        blank = form
        original = profile
        self.revision = revision
        draft = form
        self.schedule = schedule
        savedSchedule = AgentSchedule(schedule?.schedule)
        self.offerCompact = offerCompact
        namedBackend = item.multiSchedules ? backend.named : nil
        namedSchedulesEnabled = item.namedSchedulesEnabled
        initialTiming = ScheduleDraft(saved: savedSchedule, compactAfter: schedule?.schedule?.compactAfter == true, now: now)
        timing = initialTiming
        tab = profile == nil ? .schedule : .profile
    }

    var hostId: String { draft.machine }
    var hasProfile: Bool { creating || original != nil }
    var scheduleOnly: Bool { !hasProfile && schedule != nil }
    var tabbed: Bool { original != nil && schedule != nil }
    var title: String { creating ? "New agent" : "Edit agent" }
    var confirmLabel: String { creating ? "Create" : "Save" }
    var valid: Bool {
        scheduleOnly || (draft.complete && draft.iconUrlValid && permissionChosen && (!creating || harnesses.contains(draft.harness)))
    }
    var dirty: Bool { (hasProfile && draft != (original ?? blank)) || timing != initialTiming || !removedWakes.isEmpty }
    var busy: Bool { saving || deleting }

    var harness: Harness { Harness(draft.harness) }

    private var machine: AgentMachine? { machines.first { $0.id == draft.machine } }

    var agentHome: String? { machine?.agentHome }

    var createFolder: CreateFolder? {
        guard let machine, machine.canCreateFolder, let create = backend.createFolder else { return nil }
        return { try await create(machine.id, $0) }
    }

    func listFolder(_ path: String, hidden: Bool) async throws -> [FileEntry] {
        try await backend.listFolder(hostId, path, hidden)
    }

    func loadRecentFolders() async {
        let id = hostId
        let folders = try? await backend.recentFolders(id)
        guard !Task.isCancelled, id == hostId else { return }
        recentFolders = folders ?? []
    }

    private var offersGemini: Bool { machine?.gemini == true }

    private var offersGrok: Bool { machine?.grok == true }

    var harnesses: [String] {
        ["codex", "claude"] + (offersGemini ? ["antigravity"] : []) + (offersGrok ? ["grok"] : [])
            + ((machine?.openCodeModes?.isEmpty == false) ? ["opencode"] : [])
            + ((machine?.piModes?.isEmpty == false) ? ["pi"] : [])
    }

    func setMachine(_ id: String) {
        guard id != draft.machine else { return }
        draft.machine = id
        draft.cwd = nil
        recentFolders = []
        draft.model = ""
        if !harnesses.contains(draft.harness) { draft.harness = "codex" }
        if draft.plan, !offeredPermissions.contains(.plan) { draft.plan = false }
    }

    func setHarness(_ harness: String) {
        guard harness != draft.harness else { return }
        draft.harness = harness
        draft.model = ""
        if draft.plan, !offeredPermissions.contains(.plan) { draft.plan = false }
    }

    private var offeredPermissions: [PermissionMode] {
        PermissionMode.allCases.filter {
            PermissionMode.offered($0, harness: draft.harness, permissionModes: harness == .opencode ? machine?.openCodeModes : harness == .pi ? machine?.piModes : harness == .gemini ? machine?.geminiModes : harness == .grok ? machine?.grokModes : nil)
        }
    }

    private var resolvedPermission: PermissionMode? {
        let offered = offeredPermissions
        let requested: PermissionMode? = draft.plan ? .plan : PermissionMode.allCases.first { $0.id == draft.mode && $0 != .plan }
        if let requested, offered.contains(requested) { return requested }
        if requested == .plan, offered.contains(.ask) { return .ask }
        if offered.contains(.ask) { return .ask }
        return offered.first { $0 != .fullAccess }
    }

    var permissionChosen: Bool { resolvedPermission != nil }

    var permission: PermissionMode { resolvedPermission ?? .fullAccess }

    var permissions: [PermissionMode] {
        let offered = offeredPermissions
        if !creating, let current = resolvedPermission, !offered.contains(current) { return [current] + offered }
        return offered
    }

    func setPermission(_ mode: PermissionMode) {
        draft.plan = mode == .plan
        draft.mode = mode == .plan ? "ask" : mode.id
    }

    var efforts: [String] {
        guard let model = models?.first(where: { !draft.model.isEmpty && ($0.id == draft.model || $0.resolved == draft.model) }) else { return [] }
        return model.efforts ?? []
    }

    func loadModels() async {
        guard hasProfile, !draft.machine.isEmpty else { return }
        let key = draft.machine + "\n" + draft.harness
        guard key != modelsKey || models == nil else { return }
        modelsKey = key
        models = nil
        let (hostId, harness) = (draft.machine, draft.harness)
        let list = (try? await backend.models(hostId, harness)) ?? []
        guard key == draft.machine + "\n" + draft.harness else { return }
        models = list
        if creating, let last = defaultModels[harness], list.contains(where: { $0.id == last }) {
            if draft == blank { blank.model = last }
            draft.model = last
        }
    }

    func save(now: Date = .now) async -> Outcome {
        guard valid, !busy else { return .failed }
        var change = ScheduleChange.unchanged
        if schedule != nil {
            do {
                change = try Schedules.change(timing, saved: savedSchedule, savedCompact: initialTiming.compactAfter, now: now)
            } catch {
                tab = .schedule
                self.error = error.message
                return .failed
            }
        }
        saving = true
        error = nil
        defer { saving = false }
        var form = draft.trimmed
        if let p = resolvedPermission {
            form.plan = p == .plan
            form.mode = p == .plan ? "ask" : p.id
        }
        do {
            if creating {
                _ = try await backend.saveProfile(form.machine, id, form, nil, nil)
                return .created(hostId: form.machine, sessionId: id)
            }
            var profileSaved = false
            if let original, form != original {
                let effort = form.effort != original.effort ? form.effort : nil
                let next = try await backend.saveProfile(form.machine, id, form, revision, effort)
                self.original = form
                draft = form
                revision = next ?? revision
                profileSaved = true
            }
            if schedule != nil, change != .unchanged || !removedWakes.isEmpty {
                do {
                    if change != .unchanged { try await setSchedule(change) }
                    for wake in removedWakes { try await backend.cancelWake(draft.machine, id, wake) }
                } catch {
                    if profileSaved { throw AgentRefusal(text: "Profile saved. Schedule: \(AgentsBackend.refusal(error))") }
                    throw error
                }
            }
            return .closed
        } catch {
            self.error = AgentsBackend.refusal(error)
            return .failed
        }
    }

    private func setSchedule(_ change: ScheduleChange) async throws {
        guard let schedule else { return }
        var next: AgentSchedule?
        if case .set(let s) = change { next = s }
        var spec = next?.spec
        // Editing a paused schedule keeps it paused; the switch on Triggers resumes it.
        if schedule.schedule?.paused == true { spec?.paused = true }
        if timing.compactAfter { spec?.compactAfter = true }
        let params = AgentsSetScheduleParams(sessionId: id, schedule: spec, cancel: next == nil, revision: schedule.revision)
        do {
            _ = try await backend.setSchedule(draft.machine, params)
        } catch {
            if case .interval = next, AgentsBackend.refusal(error).contains("choose once or daily") {
                throw AgentRefusal(text: "Update the Outpost host on this machine to use hourly schedules.")
            }
            throw error
        }
    }

    func delete() async -> Bool {
        deleting = true
        error = nil
        defer { deleting = false }
        do {
            try await backend.delete(draft.machine, id)
            return true
        } catch {
            self.error = AgentsBackend.refusal(error)
            return false
        }
    }
}
