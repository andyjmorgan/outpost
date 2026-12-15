import Foundation
import Observation
import OutpostModel
import OutpostTransport
import OutpostWire
import UIKit
import UniformTypeIdentifiers

/// The New session sheet's state, as the web dialog keeps it: one machine's channel, its agents,
/// the folder and worktree choice, and a start that is resent unchanged until the machine answers.
@MainActor @Observable
final class NewSessionModel {
    struct Machine: Identifiable, Equatable {
        let id: String
        let label: String
    }

    /// Where the session works: a folder on the machine, or a GitHub repository the machine clones into its own folder.
    enum Origin: String { case folder, github }

    enum Harness: String, CaseIterable, Identifiable {
        case claude, codex
        case gemini = "antigravity"
        case grok
        case opencode
        case pi
        var id: String { rawValue }
        var name: String {
            switch self {
            case .claude: "Claude Code"
            case .codex: "Codex"
            case .gemini: "Gemini"
            case .grok: "Grok"
            case .opencode: "OpenCode"
            case .pi: "Pi"
            }
        }
        var mark: String {
            switch self {
            case .claude: "HarnessClaude"
            case .codex: "HarnessCodex"
            case .gemini: "HarnessGemini"
            case .grok: "HarnessGrok"
            case .opencode: "HarnessOpenCode"
            case .pi: "HarnessPi"
            }
        }
    }

    struct Attachment: Identifiable {
        let id = UUID()
        var preview: UIImage?
        var path: String?
        var error: String?
    }

    private struct Start {
        let hostId: String
        let commandId: String
        let args: [String: JSONValue]
        let folder: String
        let harness: Harness
        let model: String
    }

    let sessionId = "ses_" + UUID().uuidString.lowercased()
    private let app: AppModel

    private(set) var machines: [Machine]?
    var hostId: String? { didSet { if hostId != oldValue { machineChanged() } } }

    private(set) var info: HostHelloParams?
    private(set) var createFolder: CreateFolder?
    private(set) var linkError: String?
    private(set) var connected = false
    @ObservationIgnored private var watch: Task<Void, Never>?
    private(set) var recents: [String] = []

    private(set) var preferencesLoaded = false
    private var defaultHarness = "claude"
    private var defaultMode = "full-access"
    private var defaultModels: [String: String] = [:]

    private struct Choice: Hashable {
        let harness: Harness
        var profile: String? = nil
    }
    private var picked: Choice?
    private var usage: [Choice: UsageReadResult] = [:]
    private var attempted: Set<Choice> = []
    private(set) var checkingUsage = false

    private var geminiCatalog: [CatalogModel] = []
    private var pickedMode: String?
    var mode: String {
        get { resolveMode(for: harness, requested: pickedMode ?? defaultMode) }
        set { pickedMode = newValue }
    }
    var folder = ""

    private(set) var repoRoot: String?
    private(set) var currentBranch: String?
    private(set) var sources: [(value: String, label: String)] = []
    var worktree = false
    var branch = "outpost/session-" + String(UUID().uuidString.lowercased().replacingOccurrences(of: "-", with: "").prefix(6))
    var source = ""

    private(set) var githubFeature = false
    private(set) var github: GitHubStatus?
    var origin = Origin.folder
    var githubRepo = "" { didSet { if githubRepo != oldValue { githubBranches = nil; githubBase = "" } } }
    var githubBase = ""
    private(set) var githubBranches: [String]?
    private(set) var githubBranchError: String?

    private(set) var models: [CatalogModel]?
    private(set) var modelsFailed = false
    var model = ""

    var name = ""
    var prompt = ""
    private(set) var attachments: [Attachment] = []

    private(set) var busy = false
    private(set) var startError: String?
    private var unanswered: Start?

    /// The prompt-first layout, from the account's new_session_ui switch.
    let promptFirst: Bool
    @ObservationIgnored private let workspaces: SessionWorkspaces
    /// The workspace remembered for the chosen machine, until it has been applied.
    @ObservationIgnored private var remembered: SessionWorkspace?
    @ObservationIgnored private var pendingBase: String?
    @ObservationIgnored private var machineChosen = false
    /// Whether the workspace settings are shown; a summary otherwise.
    var workspaceOpen = true
    /// Why a remembered choice can't be used. The settings stay open until it is resolved.
    private(set) var workspaceProblem: String?
    var groupId: String?

    init(app: AppModel) {
        self.app = app
        promptFirst = app.newSessionOn
        workspaces = SessionWorkspaces(account: app.account() ?? "")
    }

    var groupsOffered: Bool { promptFirst && app.groupsOn && app.groups.loaded }
    var groups: [OutpostTransport.ActivityGroup] { app.groups.byName }

    /// A choice was made by hand: what was remembered no longer stands in the way.
    func resolve() {
        workspaceProblem = nil
        pendingBase = nil
    }

    /// The prompt has the focus: the settings fold to their summary, unless something needs fixing.
    func promptFocused() {
        guard promptFirst, workspaceProblem == nil, placeReady else { return }
        workspaceOpen = false
    }

    // MARK: Loading

    func load() async {
        async let prefs: Void = loadPreferences()
        async let hosts: Void = loadMachines()
        async let github: Void = loadGitHub()
        _ = await (prefs, hosts, github)
    }

    private func loadGitHub() async {
        let relay = app.transport.relay
        guard await relay.feature("github") else { return }
        githubFeature = true
        github = try? await relay.githubStatus()
    }

    private func loadPreferences() async {
        let prefs = app.preferences
        if !prefs.isLoaded { _ = await prefs.refresh() }
        defaultHarness = prefs.defaultHarness
        defaultMode = prefs.defaultMode
        defaultModels = Dictionary(uniqueKeysWithValues: Harness.allCases.compactMap { h in
            prefs.defaultModel(for: h.rawValue).map { (h.rawValue, $0) }
        })
        preferencesLoaded = true
    }

    private func loadMachines() async {
        let hosts = (try? await app.transport.relay.hosts()) ?? []
        let named = Dictionary(app.activity.hosts.map { ($0.hostId, $0.machine) }, uniquingKeysWith: { a, _ in a })
        machines = hosts.filter(\.online).map { host in
            Machine(id: host.hostId, label: app.activity.renamed[host.hostId] ?? host.name ?? named[host.hostId] ?? "Unnamed machine")
        }
        .sorted { $0.label.localizedCompare($1.label) == .orderedAscending }
        if hostId == nil, promptFirst, let last = workspaces.lastMachine {
            if machines?.contains(where: { $0.id == last }) == true {
                hostId = last
                return
            }
            let name = app.activity.renamed[last] ?? named[last] ?? hosts.first { $0.hostId == last }?.name ?? "Your last machine"
            if let first = machines?.first?.id { hostId = first }
            workspaceProblem = "\(name) is offline. Choose a machine to start on."
            workspaceOpen = true
            return
        }
        if hostId == nil { hostId = machines?.first?.id }
    }

    /// Opens the machine's channel and reads what the form needs from it; run again when the machine changes.
    func connect() async {
        guard let hostId else { return }
        connected = false
        linkError = nil
        do {
            let conn = try await app.transport.manager.connect(hostId)
            let result = try await conn.call(HostMethods.hostInfo, NoParams())
            guard hostId == self.hostId else { return }
            info = result.host
            let files = FileActionsAllowed(scopes: Set(result.scopes), capabilities: Set(result.host?.capabilities ?? []))
            createFolder = files.mkdir ? { try await conn.createFolder($0) } : nil
            let sessions = try await conn.call(HostMethods.claudeSessionsList, NoParams()).sessions
            guard hostId == self.hostId else { return }
            recents = Self.recentFolders(sessions)
            if folder.isEmpty, promptFirst {
                apply(remembered, home: result.host?.home)
            } else if folder.isEmpty {
                let last = UserDefaults.standard.dictionary(forKey: Self.lastFolderKey)?[hostId] as? String
                folder = last.flatMap { PathText.isAbsolute($0) ? $0 : nil } ?? result.host?.home ?? "/"
                let defaults = UserDefaults.standard
                if defaults.dictionary(forKey: Self.lastOriginKey)?[hostId] as? String == Origin.github.rawValue,
                   let repo = defaults.dictionary(forKey: Self.lastRepoKey)?[hostId] as? String, !repo.isEmpty {
                    origin = .github
                    githubRepo = repo
                }
            }
            connected = true
            watch?.cancel()
            watch = Task { [weak self] in
                let reason = await conn.waitForClose()
                guard let self, !Task.isCancelled, hostId == self.hostId else { return }
                self.connected = false
                self.linkError = reason.message
                guard !reason.isFinal else { return }
                try? await Task.sleep(for: .seconds(2))
                guard !Task.isCancelled, hostId == self.hostId else { return }
                await self.connect()
            }
        } catch {
            guard hostId == self.hostId else { return }
            linkError = SessionScreenModel.describe(error)
        }
    }

    nonisolated static func recentFolders(_ sessions: [ClaudeSession]) -> [String] {
        var seen = Set<String>()
        return sessions.sorted { ($0.updatedAt ?? "") > ($1.updatedAt ?? "") }
            .compactMap(\.cwd)
            .filter { !$0.isEmpty && !$0.contains("/.claude/worktrees/") && seen.insert($0).inserted }
            .prefix(5).map { $0 }
    }

    private func apply(_ w: SessionWorkspace?, home: String?) {
        guard let w else {
            folder = home ?? "/"
            return
        }
        origin = w.origin == .github ? .github : .folder
        folder = w.folder ?? home ?? "/"
        if w.origin == .github { githubRepo = w.repo ?? "" }
        worktree = w.worktree
        pendingBase = w.base
    }

    private func machineChanged() {
        watch?.cancel()
        info = nil
        createFolder = nil
        connected = false
        folder = ""
        repoRoot = nil
        currentBranch = nil
        sources = []
        worktree = false
        source = ""
        origin = .folder
        recents = []
        attachments = []
        usage = [:]
        models = nil
        model = ""
        geminiCatalog = []
        attempted = []
        picked = nil
        guard promptFirst, let hostId else { return }
        // The first machine is the form's choice; any later one is the person's.
        if machineChosen { workspaceProblem = nil }
        machineChosen = true
        let w = workspaces.workspace(for: hostId)
        remembered = w
        pendingBase = nil
        groupId = w?.group(in: app.groups.groups.map(\.id))
        workspaceOpen = w == nil || workspaceProblem != nil
    }

    // MARK: Agent

    private func tool(_ h: Harness) -> ToolVersion? {
        switch h {
        case .claude: info?.claude
        case .codex: info?.codex
        case .gemini: info?.antigravity
        case .grok: app.grok ? info?.grok : nil
        case .opencode: info?.opencode
        case .pi: info?.pi
        }
    }

    var offeredHarnesses: [Harness] {
        Harness.allCases.filter { ($0 != .opencode || app.transport.openCodeOn) && ($0 != .pi || app.transport.piOn) }
    }

    /// Gemini, Grok, OpenCode and Pi are offered when the machine advertises permission modes for them.
    func installed(_ h: Harness) -> Bool {
        guard offeredHarnesses.contains(h), let tool = tool(h) else { return false }
        return h == .claude || h == .codex || !(tool.permissionModes ?? []).isEmpty
    }

    var candidates: [Harness] { Harness.allCases.filter(installed) }

    func profiles(_ h: Harness) -> [String] {
        h == .gemini || h == .grok ? [] : tool(h)?.profiles ?? []
    }

    /// The permission modes the machine accepts for this agent; Codex has no Plan.
    func modes(_ h: Harness?) -> [String] {
        let all = ["full-access", "auto", "accept-edits", "ask", "plan"]
        guard let h else { return all }
        if h == .codex { return all.filter { $0 != "plan" } }
        if let listed = tool(h)?.permissionModes, !listed.isEmpty {
            let canPlan = listed.contains(.ask)
            return all.filter { m in m == "plan" ? canPlan : listed.contains { $0.rawValue == m } }
        }
        return all
    }

    private func resolveMode(for h: Harness?, requested: String) -> String {
        let allowed = modes(h)
        if allowed.contains(requested) { return requested }
        if requested == "plan", allowed.contains("ask") { return "ask" }
        if allowed.contains("ask") { return "ask" }
        if let safe = allowed.first(where: { $0 != "full-access" }) { return safe }
        return ""
    }

    private var choices: [Choice] {
        candidates.flatMap { h in
            [Choice(harness: h)] + profiles(h).map { Choice(harness: h, profile: $0) }
        }
    }

    private var suggestedGeminiModel: CatalogModel? {
        let native = geminiCatalog.filter { $0.id.hasPrefix("gemini-") }
        return native.first { $0.id == defaultModels[Harness.gemini.rawValue] }
            ?? native.first { $0.default == true } ?? native.first
    }

    private var selection: Choice? {
        if let picked, installed(picked.harness) { return picked }
        guard preferencesLoaded else { return nil }
        if let preferred { return Choice(harness: preferred) }
        let available = choices
        if available.count == 1, available.first?.harness != .gemini { return available.first }
        guard available.allSatisfy(attempted.contains) else { return nil }
        let eligible = available.filter { $0.harness != .gemini || suggestedGeminiModel != nil }
        let now = Date()
        return eligible.min { Self.betterHeadroom((usage[$0], $0.harness), (usage[$1], $1.harness), now: now) }
    }

    /// The default agent where the machine has it. Otherwise, as for a lowest-usage default (and
    /// one this app cannot start, such as Grok), the most headroom among the agents it has.
    private var preferred: Harness? {
        guard defaultHarness != "lowest-usage", let h = Harness(rawValue: defaultHarness), installed(h) else { return nil }
        return h
    }

    /// The dialog chooses the agent: nothing picked, and no default agent this machine has.
    private var automatic: Bool { picked == nil && preferred == nil }

    var harness: Harness? { selection?.harness }
    var profile: String? { selection?.profile }
    var usable: Bool { selection.map { choices.contains($0) } ?? false }
    var automaticGemini: Bool { automatic && harness == .gemini }

    func pick(_ h: Harness, profile: String? = nil) {
        guard installed(h) else { return }
        picked = Choice(harness: h, profile: profile)
        if let pickedMode, !modes(h).contains(pickedMode) {
            self.pickedMode = nil
        }
    }

    func loadUsage() async {
        let wanted = automatic ? choices : [selection].compactMap { $0 }
        let missing = wanted.filter { !attempted.contains($0) }
        guard let hostId, connected, !missing.isEmpty, let conn = try? await app.transport.manager.connect(hostId) else { return }
        checkingUsage = true
        defer { checkingUsage = false }
        for choice in missing {
            let params = HarnessParams(harness: OutpostWire.Harness(rawValue: choice.harness.rawValue), profile: choice.profile)
            let result = try? await conn.call(HostMethods.usageRead, params, timeout: .seconds(60))
            guard hostId == self.hostId, !Task.isCancelled else { return }
            if choice.harness == .gemini && automatic {
                let catalog = try? await conn.call(HostMethods.modelsList, params, timeout: .seconds(60))
                guard hostId == self.hostId, !Task.isCancelled else { return }
                geminiCatalog = catalog?.models ?? []
            }
            usage[choice] = result
            attempted.insert(choice)
        }
    }

    nonisolated private static let headroomReserve = 0.1

    nonisolated private static func relevantWindows(_ result: UsageReadResult?, _ h: Harness) -> [CatalogLimit] {
        (result?.limits ?? []).filter { limit in
            guard limit.usedPercent.isFinite else { return false }
            return switch h {
            case .claude: ["five_hour", "seven_day"].contains(limit.id)
            case .codex: true
            case .opencode, .pi: false
            case .gemini: limit.id.hasPrefix("gemini-")
            case .grok: true
            }
        }
    }

    nonisolated private static func windowRate(_ limit: CatalogLimit, now: Date) -> Double {
        let remaining = min(1, max(0, (100 - limit.usedPercent) / 100))
        let spare = max(0, remaining - headroomReserve)
        guard spare > 0 else { return 0 }
        let fractionLeft: Double
        if let at = limit.resetsAt.flatMap(Timestamp.parse), at > now,
           let window = limit.windowSeconds, window > 0 {
            fractionLeft = min(1, at.timeIntervalSince(now) / Double(window))
        } else {
            fractionLeft = 1
        }
        return spare / ((1 - headroomReserve) * fractionLeft)
    }

    /// Expiring capacity available to spend before the next reset. Higher wins.
    /// Mirrors `headroomScore` in `web/src/outpost/catalog.ts`.
    nonisolated static func headroomScore(_ result: UsageReadResult?, _ h: Harness, now: Date = Date()) -> Double? {
        let windows = relevantWindows(result, h)
        guard !windows.isEmpty else { return nil }
        let maxWindow = windows.compactMap(\.windowSeconds).filter { $0 > 0 }.max() ?? 0
        let primary = maxWindow > 0
            ? windows.filter { ($0.windowSeconds ?? 0) <= 0 || $0.windowSeconds == maxWindow }
            : windows
        let shorter = maxWindow > 0
            ? windows.filter { ($0.windowSeconds ?? 0) > 0 && ($0.windowSeconds ?? 0) < maxWindow }
            : []
        let primaryRate = primary.map { windowRate($0, now: now) }.min() ?? 0
        let shortRate = shorter.map { windowRate($0, now: now) }.min() ?? 1
        return primaryRate <= 1 ? min(primaryRate, shortRate) : primaryRate * min(1, shortRate)
    }

    nonisolated static func tightest(_ result: UsageReadResult?, _ h: Harness, now: Date = Date()) -> CatalogLimit? {
        let windows = relevantWindows(result, h)
        return windows.dropFirst().reduce(windows.first) { best, w in
            guard let best else { return w }
            if w.usedPercent != best.usedPercent { return w.usedPercent > best.usedPercent ? w : best }
            return windowRate(w, now: now) < windowRate(best, now: now) ? w : best
        }
    }

    nonisolated static func used(_ result: UsageReadResult?, _ h: Harness) -> Double? {
        tightest(result, h)?.usedPercent
    }

    /// True when `lhs` should rank strictly ahead of `rhs` for Most headroom.
    nonisolated static func betterHeadroom(
        _ lhs: (UsageReadResult?, Harness),
        _ rhs: (UsageReadResult?, Harness),
        now: Date = Date()
    ) -> Bool {
        let scoreL = headroomScore(lhs.0, lhs.1, now: now)
        let scoreR = headroomScore(rhs.0, rhs.1, now: now)
        switch (scoreL, scoreR) {
        case (nil, nil): return false
        case (_?, nil): return true
        case (nil, _?): return false
        case let (l?, r?):
            if l != r { return l > r }
            return (tightest(lhs.0, lhs.1, now: now)?.usedPercent ?? .infinity)
                < (tightest(rhs.0, rhs.1, now: now)?.usedPercent ?? .infinity)
        }
    }

    nonisolated static func usageLine(for result: UsageReadResult?, harness: Harness, now: Date = Date()) -> String? {
        guard let result, let limit = tightest(result, harness, now: now) else { return nil }
        var line = "\(Int((100 - limit.usedPercent).rounded()))% left"
        let reset = UsageText.resetsIn(limit.resetsAt, now: now)
        if !reset.isEmpty { line += " · \(reset)" }
        if harness == .claude, let fable = result.limits.first(where: { $0.id == "seven_day_fable" }) {
            line += " · Fable \(Int((100 - fable.usedPercent).rounded()))%"
        }
        return line
    }

    var usageLine: String {
        if selection == nil, candidates == [.gemini], attempted.contains(Choice(harness: .gemini)) {
            return "No native Gemini model available"
        }
        guard let choice = selection, let line = Self.usageLine(for: usage[choice], harness: choice.harness) else {
            return checkingUsage || (!connected && hostId != nil) ? "Checking usage…" : "Usage unavailable"
        }
        return line
    }

    // MARK: Models

    func loadModels() async {
        guard let hostId, connected, let choice = selection, usable else { return }
        let h = choice.harness
        if automaticGemini, let suggestedGeminiModel {
            models = geminiCatalog
            modelsFailed = false
            model = suggestedGeminiModel.id
            return
        }
        models = nil
        modelsFailed = false
        model = ""
        do {
            let conn = try await app.transport.manager.connect(hostId)
            let list = try await conn.call(HostMethods.modelsList, HarnessParams(harness: OutpostWire.Harness(rawValue: h.rawValue), profile: choice.profile), timeout: .seconds(60)).models
            guard hostId == self.hostId, choice == selection else { return }
            models = list
            if let last = defaultModels[h.rawValue], list.contains(where: { $0.id == last }) { model = last }
        } catch {
            guard !Task.isCancelled, !(error is CancellationError), hostId == self.hostId, choice == selection else { return }
            modelsFailed = true
        }
    }

    // MARK: Folder and worktree

    func readRepo() async {
        guard let hostId, connected, PathText.isAbsolute(folder) else { return }
        let path = folder
        do {
            let conn = try await app.transport.manager.connect(hostId)
            let git = try await conn.call(HostMethods.gitInfo, GitPathParams(path: path, allowOutsideHome: true))
            guard path == folder else { return }
            guard git.isRepo, let root = git.mainWorktree ?? git.root else {
                if promptFirst, origin == .folder, worktree, pendingBase != nil {
                    workspaceProblem = "\(tilde(path)) is no longer a git repository."
                    workspaceOpen = true
                    pendingBase = nil
                }
                clearRepo()
                return
            }
            let branches = try await conn.call(HostMethods.gitBranches, GitCwdParams(cwd: root, allowOutsideHome: true))
            guard path == folder else { return }
            repoRoot = root
            currentBranch = branches.current ?? git.branch
            sources = (branches.publishedMain.map { [("published \($0)", "Latest published · \($0)")] } ?? [])
                + branches.branches.map { ($0, $0 == "main" ? "Local main" : $0) }
            if let base = pendingBase, origin == .folder {
                pendingBase = nil
                if sources.contains(where: { $0.value == base }) {
                    source = base
                } else if worktree {
                    workspaceProblem = "\(base.replacingOccurrences(of: "published ", with: "")) is no longer a branch here. Choose where to start from."
                    workspaceOpen = true
                }
            }
            if source.isEmpty || !sources.contains(where: { $0.value == source }) {
                if let published = branches.publishedMain, (branches.current ?? "main") == "main" {
                    source = "published \(published)"
                } else {
                    source = branches.current ?? branches.branches.first ?? ""
                }
            }
        } catch {
            clearRepo()
        }
    }

    private func clearRepo() {
        repoRoot = nil
        currentBranch = nil
        sources = []
        worktree = false
    }

    func choose(folder path: String) {
        resolve()
        guard path != folder else { return }
        folder = path
        source = ""
    }

    var branchValid: Bool { Self.validBranch(branch) }

    nonisolated static func validBranch(_ b: String) -> Bool {
        guard !b.isEmpty, b.range(of: "^[A-Za-z0-9._/-]+$", options: .regularExpression) != nil else { return false }
        return !b.hasPrefix("-") && !b.hasPrefix("/") && !b.hasSuffix("/") && !b.hasSuffix(".lock")
            && !b.contains("..") && !b.contains("//")
    }

    func tilde(_ path: String) -> String {
        guard let home = info?.home, !home.isEmpty else { return path }
        if path == home { return "~" }
        return path.hasPrefix(home + "/") ? "~" + path.dropFirst(home.count) : path
    }

    var worktreePath: String {
        let leaf = branch.split(separator: "/").last.map(String.init) ?? branch
        return tilde((repoRoot ?? folder) + "/.claude/worktrees/" + leaf)
    }

    // MARK: GitHub

    static let githubCapability = "session.github"

    /// Behind the github flag, and only where the server has GitHub, the account has connected
    /// it (or needs to reconnect), and the machine can clone.
    var githubOffered: Bool {
        githubFeature && github?.enabled == true && info?.capabilities.contains(Self.githubCapability) == true
    }

    var fromGitHub: Bool { githubOffered && origin == .github }

    /// The folder the machine clones a repository into, under its home (gitops.GitHubReposDir).
    var githubFolder: String {
        guard !githubRepo.isEmpty, let home = info?.home, !home.isEmpty else { return "" }
        return home.replacingOccurrences(of: "/+$", with: "", options: .regularExpression) + "/outpost/repos/" + githubRepo.lowercased()
    }

    var githubWorktreePath: String {
        let leaf = branch.split(separator: "/").last.map(String.init) ?? branch
        return tilde(githubFolder + "/.claude/worktrees/" + leaf)
    }

    func repos() async throws -> [GitHubRepo] {
        try await app.transport.relay.githubRepos()
    }

    /// The chosen repository's branches, its default first; the default is chosen unless one of them already is.
    func loadBranches() async {
        let repo = githubRepo
        guard fromGitHub, github?.connected == true, !repo.isEmpty else { return }
        githubBranchError = nil
        do {
            let list = try await app.transport.relay.githubBranches(repo)
            guard repo == githubRepo else { return }
            githubBranches = list
            if let base = pendingBase {
                pendingBase = nil
                if list.contains(base) { githubBase = base } else {
                    workspaceProblem = "\(base) is no longer a branch of \(repo). Choose where to start from."
                    workspaceOpen = true
                }
            }
            if !list.contains(githubBase) { githubBase = list.first ?? "" }
        } catch {
            guard repo == githubRepo else { return }
            githubBranchError = MCPAccess.refusal(error)
        }
    }

    func choose(repo: GitHubRepo) {
        resolve()
        guard repo.fullName != githubRepo else { return }
        githubRepo = repo.fullName
        githubBase = repo.defaultBranch
    }

    // MARK: Images

    var canAttach: Bool { connected && info?.home != nil && !busy }

    func attach(_ data: Data, type: UTType?) async {
        guard let hostId, let home = info?.home else { return }
        let preview = UIImage(data: data).map { $0.preparingThumbnail(of: CGSize(width: 168, height: 168)) ?? $0 }
        let attachment = Attachment(preview: preview)
        attachments.append(attachment)
        let id = attachment.id
        guard let (bytes, ext) = SessionScreenModel.prepare(data, type: type) else {
            update(id) { $0.error = "This image could not be read." }
            return
        }
        let path = home.replacingOccurrences(of: "/+$", with: "", options: .regularExpression)
            + "/.cache/outpost/attachments/\(sessionId)/\(UUID().uuidString.lowercased()).\(ext)"
        do {
            let conn = try await app.transport.manager.connect(hostId)
            let written = try await conn.call(HostMethods.filesWrite,
                                              FilesWriteParams(path: path, data: bytes.base64EncodedString(), mkdirs: true),
                                              timeout: .seconds(60))
            update(id) { $0.path = written.path }
        } catch {
            update(id) { $0.error = SessionScreenModel.describe(error) }
        }
    }

    func remove(_ id: UUID) { attachments.removeAll { $0.id == id } }

    private func update(_ id: UUID, _ change: (inout Attachment) -> Void) {
        if let i = attachments.firstIndex(where: { $0.id == id }) { change(&attachments[i]) }
    }

    var imageFailed: Bool { attachments.contains { $0.error != nil } }

    // MARK: Create

    var locked: Bool { busy || unanswered != nil }

    private var placeReady: Bool {
        fromGitHub
            ? github?.connected == true && !githubFolder.isEmpty && !githubBase.isEmpty && branchValid
            : PathText.isAbsolute(folder.trimmingCharacters(in: .whitespaces)) && (!worktree || (branchValid && !source.isEmpty))
    }

    /// Where the session will start, and on which branches, for the folded workspace.
    var workspaceSummary: (place: String, branches: String) {
        if fromGitHub {
            return (githubRepo.isEmpty ? "Choose a repository" : githubRepo, githubBase.isEmpty ? branch : "\(branch) from \(githubBase)")
        }
        let place = folder.isEmpty ? "Choose a folder" : tilde(folder)
        if worktree {
            let from = sources.first { $0.value == source }?.label ?? source
            return (place, from.isEmpty ? branch : "\(branch) from \(from)")
        }
        return (place, currentBranch.map { "On \($0)" } ?? "")
    }

    var canCreate: Bool {
        if let unanswered { return !busy && (unanswered.harness != .opencode || app.transport.openCodeOn) && (unanswered.harness != .pi || app.transport.piOn) }
        return connected && usable && !mode.isEmpty
            && (!automaticGemini || !model.isEmpty) && placeReady && !busy
            && !attachments.contains { $0.path == nil && $0.error == nil } && !imageFailed
    }

    var hasDraft: Bool {
        !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            || !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !attachments.isEmpty
    }

    /// Answers the machine and session to open on success; nil when it was refused or not answered.
    func create() async -> (hostId: String, sessionId: String)? {
        guard canCreate, let start = unanswered ?? makeStart() else { return nil }
        busy = true
        startError = nil
        defer { busy = false }
        do {
            let command = Command(id: start.commandId, op: "session.start", args: .object(start.args))
            var lastError: Error = ChannelClosed(.known(.closed))
            var sent = false
            for attempt in 0..<3 {
                if attempt > 0 { try? await Task.sleep(for: .milliseconds(500 * attempt)) }
                do {
                    let conn = try await app.transport.manager.connect(start.hostId)
                    _ = try await conn.call(HostMethods.command, command)
                    sent = true
                    break
                } catch let closed as ChannelClosed {
                    lastError = closed
                    if closed.reason.isFinal { break }
                }
            }
            guard sent else { throw lastError }
            unanswered = nil
            remember(start)
            if promptFirst { rememberWorkspace(start) }
            return (start.hostId, sessionId)
        } catch let refused as OutpostTransport.RpcError {
            unanswered = nil
            startError = refused.message.isEmpty ? "The session could not be started." : refused.message
        } catch is CallTimedOut {
            unanswered = start
            startError = "The machine did not answer. It may have started anyway: Create asks again with the same settings."
        } catch {
            unanswered = start
            startError = "The machine is not reachable right now. It may have started anyway: Create asks again with the same settings."
        }
        return nil
    }

    private func makeStart() -> Start? {
        guard let hostId, let h = harness else { return nil }
        let picked = fromGitHub ? "" : folder.trimmingCharacters(in: .whitespaces)
        var args: [String: JSONValue] = [
            "sessionId": .string(sessionId), "harness": .string(h.rawValue), "cwd": .string(fromGitHub ? githubFolder : picked),
            "mode": .string(mode == "plan" ? "ask" : mode),
        ]
        if let profile { args["profile"] = .string(profile) }
        if mode == "plan" { args["plan"] = .bool(true) }
        if fromGitHub {
            args["worktree"] = .object(["branch": .string(branch), "from": .string(githubBase), "background": .bool(true),
                                        "github": .string(githubRepo)])
        } else if worktree {
            args["worktree"] = .object(["branch": .string(branch), "from": .string(source), "background": .bool(true)])
        }
        let title = name.trimmingCharacters(in: .whitespacesAndNewlines)
        if !title.isEmpty { args["title"] = .string(title) }
        let chosenModel = model.trimmingCharacters(in: .whitespaces)
        if !chosenModel.isEmpty { args["model"] = .string(chosenModel) }
        let text = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        if !text.isEmpty { args["prompt"] = .string(text) }
        let images = attachments.compactMap(\.path)
        if !images.isEmpty { args["images"] = .array(images.map(JSONValue.string)) }
        if !text.isEmpty || !images.isEmpty { args["messageId"] = .string("msg_" + UUID().uuidString.lowercased()) }
        return Start(hostId: hostId, commandId: UUID().uuidString.lowercased(), args: args, folder: picked, harness: h, model: chosenModel)
    }

    private static let lastFolderKey = "outpost.lastFolder"
    private static let lastOriginKey = "outpost.lastOrigin"
    private static let lastRepoKey = "outpost.lastRepo"

    private func rememberWorkspace(_ start: Start) {
        let group = groupsOffered ? groupId : nil
        let w = fromGitHub
            ? SessionWorkspace(origin: .github, repo: githubRepo, base: githubBase, worktree: true, groupId: group)
            : SessionWorkspace(origin: .folder, folder: start.folder, base: worktree ? source : nil, worktree: worktree, groupId: group)
        workspaces.remember(w, for: start.hostId)
        guard let group else { return }
        let groups = app.groups, toasts = app.toasts, sessionId = sessionId
        Task {
            do { try await groups.assign(hostId: start.hostId, sessionId: sessionId, groupId: group) } catch {
                toasts.show(OPToast(id: "new-session-group", kind: .error, title: "The session started, but not in its group. \(error.localizedDescription)"))
            }
        }
    }

    private func remember(_ start: Start) {
        let defaults = UserDefaults.standard
        var origins = defaults.dictionary(forKey: Self.lastOriginKey) ?? [:]
        origins[start.hostId] = (fromGitHub ? Origin.github : Origin.folder).rawValue
        defaults.set(origins, forKey: Self.lastOriginKey)
        if fromGitHub {
            var repos = defaults.dictionary(forKey: Self.lastRepoKey) ?? [:]
            repos[start.hostId] = githubRepo
            defaults.set(repos, forKey: Self.lastRepoKey)
        }
        if !fromGitHub, !start.folder.isEmpty {
            var folders = UserDefaults.standard.dictionary(forKey: Self.lastFolderKey) ?? [:]
            folders[start.hostId] = start.folder
            UserDefaults.standard.set(folders, forKey: Self.lastFolderKey)
        }
        guard (defaultModels[start.harness.rawValue] ?? "") != start.model else { return }
        defaultModels[start.harness.rawValue] = start.model
        let merged = JSONValue.object(defaultModels.mapValues(JSONValue.string))
        let prefs = app.preferences
        Task { try? await prefs.save(["defaultModel": merged]) }
    }

    // MARK: Folder listing

    func list(_ path: String, hidden: Bool) async throws -> [FileEntry] {
        guard let hostId else { return [] }
        let conn = try await app.transport.manager.connect(hostId)
        return try await conn.call(HostMethods.filesList, FilesListParams(path: path, includeDotNames: hidden, allowOutsideHome: true)).entries
    }
}
extension NewSessionModel: Identifiable { nonisolated var id: String { sessionId } }
