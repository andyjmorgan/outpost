import OutpostModel
import OutpostTransport
import SwiftUI

struct DetailsSheet: View {
    let panes: SessionPanes
    let model: SessionScreenModel
    let workspace: [(String, String)]
    var inline = false
    @State private var details: SessionDetails?
    @State private var failed = false
    @State private var asking = false
    @State private var signIns: [String: ToolServerSignIn] = [:]
    @State private var compacting = false
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @Environment(\.op) private var c

    private var connected: Bool {
        if case .ready = model.connection { true } else { false }
    }

    private var busy: Bool {
        ["running", "starting", "waiting"].contains(model.session?.status ?? "")
    }

    private var waitingOnSignIn: Bool { signIns.values.contains { $0.live } }

    var body: some View {
        if inline {
            panel
        } else {
            NavigationStack {
                panel
                    .navigationTitle("Session details")
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        ToolbarItem(placement: .confirmationAction) {
                            OPCloseButton()
                        }
                    }
            }
        }
    }

    private var passive: Bool { inline && model.capabilities.contains("session.inspect.ifRunning") }

    private var panel: some View {
        ScrollView {
            DetailsBody(details: details, phase: phase, workspace: workspace, repositories: model.session?.repositories ?? [],
                        pullRequests: model.session?.pullRequests ?? [],
                        canSignIn: model.canSteer && model.session?.harness == "claude",
                        configuredServerHarness: model.session.flatMap { ["antigravity", "grok", "opencode", "pi"].contains($0.harness.rawValue) ? Harness($0.harness.rawValue).displayName : nil },
                        signIns: signIns, wake: { Task { await ask(ifRunning: false) } },
                        signIn: { name in Task { await signIn(name) } },
                        retry: { name in Task { await reconnect(name) } },
                        open: { openURL($0) })
        }
        .refreshable { await ask() }
        .background(c.background)
        .safeAreaInset(edge: .bottom, spacing: 0) {
            if model.canSteer {
                HStack {
                    Spacer()
                    Button(compacting ? "Compacting…" : "Compact") { Task { await compact() } }
                        .opStyle(.outline, size: .small)
                        .disabled(busy || compacting || !connected)
                }
                .padding(.horizontal, 16).padding(.vertical, 12)
                .background(c.background)
                .overlay(alignment: .top) { Rectangle().fill(c.border).frame(height: 1) }
            }
        }
        .task(id: connected) { if connected { await ask() } }
        .onChange(of: busy) { _, now in
            if inline, !now, connected { Task { await ask() } }
        }
        .task(id: waitingOnSignIn) {
            while waitingOnSignIn, !Task.isCancelled {
                try? await Task.sleep(for: .seconds(4))
                guard !Task.isCancelled else { return }
                await ask()
            }
        }
    }

    private var phase: DetailsBody.Phase {
        if details != nil { return .shown }
        if failed { return .failed }
        return connected ? .asking : .waiting
    }

    private func ask(ifRunning: Bool? = nil) async {
        guard !asking else { return }
        asking = true
        defer { asking = false }
        do {
            let next = try await panes.inspect(ifRunning: ifRunning ?? passive)
            details = next
            failed = false
            for server in next.mcpServers where server.status == "connected" {
                if let sign = signIns[server.name], !sign.isError { signIns[server.name] = nil }
            }
        } catch {
            failed = true
        }
    }

    private func signIn(_ server: String) async {
        signIns[server] = .starting
        do {
            let result = try await panes.signIn(server)
            signIns[server] = .waiting(url: result.url, since: .now)
            if let url = URL(string: result.url), WebLink.allows(url) { openURL(url) }
            await ask()
        } catch {
            signIns[server] = .error(SessionScreenModel.describe(error))
        }
    }

    private func reconnect(_ server: String) async {
        signIns[server] = .reconnecting
        do {
            try await panes.reconnect(server)
            signIns[server] = nil
            await ask()
        } catch {
            signIns[server] = .error(SessionScreenModel.describe(error))
        }
    }

    private func compact() async {
        compacting = true
        defer { compacting = false }
        if await model.compact(), !inline { dismiss() }
    }
}

enum ToolServerSignIn: Equatable {
    case starting, reconnecting
    case waiting(url: String, since: Date)
    case error(String)

    var live: Bool {
        guard case .waiting(let url, let since) = self else { return false }
        return Date.now.timeIntervalSince(since) < (url.isEmpty ? 60 : 600)
    }

    var isError: Bool { if case .error = self { true } else { false } }
}

struct DetailsBody: View {
    enum Phase { case asking, waiting, failed, shown }

    let details: SessionDetails?
    let phase: Phase
    let workspace: [(String, String)]
    var repositories: [SessionRepository] = []
    var pullRequests: [SessionPullRequest] = []
    var canSignIn = false
    /// An agent driven over ACP reports no live connection count, only what Outpost configured.
    var configuredServerHarness: String? = nil
    var signIns: [String: ToolServerSignIn] = [:]
    var wake: () -> Void = {}
    var signIn: (String) -> Void = { _ in }
    var retry: (String) -> Void = { _ in }
    var open: (URL) -> Void = { _ in }
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if !workspace.isEmpty {
                DetailsSection(title: "Workspace") { workspaceRows }
            }
            if !repositories.isEmpty {
                DetailsSection(title: "Repositories") {
                    VStack(alignment: .leading, spacing: 10) {
                        ForEach(repositories, id: \.self) { repo in
                            VStack(alignment: .leading, spacing: 6) {
                                if let github = repo.github, let url = URL(string: "https://github.com/\(github)") {
                                    Link(destination: url) { SessionRepositoryChip(repository: repo, full: true).contentShape(Rectangle()) }
                                        .buttonStyle(.plain)
                                        .accessibilityHint("Opens on GitHub")
                                } else {
                                    SessionRepositoryChip(repository: repo, full: true)
                                }
                                ForEach(pullRequests.filter { $0.repo.lowercased() == repo.github?.lowercased() }, id: \.self) { pull in
                                    if let url = URL(string: "https://github.com/\(pull.repo)/pull/\(pull.number)") {
                                        Link(destination: url) {
                                            HStack(alignment: .firstTextBaseline, spacing: 8) {
                                                SessionPullRequestChip(pull: pull).fixedSize()
                                                Text(verbatim: pull.title).opFont(.footnote).foregroundStyle(c.foreground)
                                                    .lineLimit(1).truncationMode(.tail)
                                                    .frame(maxWidth: .infinity, alignment: .leading)
                                            }
                                            .contentShape(Rectangle())
                                        }
                                        .buttonStyle(.plain)
                                    }
                                }
                            }
                        }
                    }
                }
            }
            switch phase {
            case .asking: status("Asking the machine…")
            case .waiting: status("Waiting for the machine…")
            case .failed: status("The machine could not be asked for this session’s details.")
            case .shown: EmptyView()
            }
            if let context = details?.context {
                DetailsSection(title: "Context", aside: TokenCount.contextAside(used: context.used, window: context.window)) {
                    ContextBreakdown(context: context)
                }
            }
            if let details {
                if details.dormant == true {
                    DetailsSection(title: "Tool servers") {
                        HStack {
                            Text("Not running.").opFont(.footnote).foregroundStyle(c.faintForeground)
                            Spacer()
                            Button("Start and inspect", action: wake).opStyle(.outline, size: .small)
                        }
                    }
                } else {
                    DetailsSection(title: "Tool servers", aside: configuredServerHarness != nil ? nil : ToolServerState.aside(details.mcpServers)) {
                        if details.mcpServers.isEmpty {
                            Text(configuredServerHarness.map { "\($0) does not report its tool server list." } ?? "None.").opFont(.footnote).foregroundStyle(c.faintForeground)
                        } else {
                            VStack(alignment: .leading, spacing: 4) {
                                ForEach(details.mcpServers, id: \.name) { server in
                                    ToolServerRow(server: server, canSignIn: canSignIn, sign: signIns[server.name],
                                                  signIn: { signIn(server.name) }, retry: { retry(server.name) }, open: open)
                                }
                            }
                        }
                    }
                }
                if let total = details.total {
                    DetailsSection(title: "Tokens") {
                        VStack(spacing: 4) {
                            if let last = details.lastTurn { pair("Last turn", TokenCount.inOut(last)) }
                            pair("This session", TokenCount.inOut(total))
                        }
                    }
                }
            }
        }
    }

    private var workspaceRows: some View {
        Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 12, verticalSpacing: 6) {
            ForEach(workspace, id: \.0) { label, value in
                GridRow {
                    Text(label).opFont(.footnote).foregroundStyle(c.mutedForeground)
                    HStack(spacing: 6) {
                        Text(verbatim: value).opFont(.mono).foregroundStyle(c.foreground)
                            .lineLimit(1).truncationMode(.middle)
                            .frame(maxWidth: .infinity, alignment: .leading)
                        if label == "Path" { CopyButton(text: value, label: "Copy path") }
                    }
                }
            }
        }
    }

    private func status(_ text: String) -> some View {
        Text(text).opFont(.footnote).foregroundStyle(c.mutedForeground)
            .padding(.horizontal, 16).padding(.vertical, 12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
    }

    private func pair(_ label: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(label).opFont(.callout).foregroundStyle(c.foreground)
            Spacer()
            Text(value).opFont(.mono).foregroundStyle(c.mutedForeground).monospacedDigit()
        }
        .accessibilityElement(children: .combine)
    }
}

struct DetailsSection<Content: View>: View {
    let title: String
    var aside: String?
    @ViewBuilder var content: Content
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline) {
                Text(title).opFont(.footnoteStrong).foregroundStyle(c.mutedForeground)
                    .accessibilityAddTraits(.isHeader)
                Spacer()
                if let aside { Text(aside).opFont(.monoSmall).foregroundStyle(c.faintForeground).monospacedDigit() }
            }
            content
        }
        .padding(.horizontal, 16).padding(.vertical, 12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
    }
}

struct ContextBreakdown: View {
    let context: SessionContext
    @Environment(\.op) private var c

    private var tints: [Color] { [c.accent, c.info, c.plum, c.success, c.warning, c.danger] }
    private var used: [SessionContextPartsItem] { context.parts.filter { $0.kind == "used" } }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if !used.isEmpty, context.window > 0 {
                bar.padding(.bottom, 10)
            }
            VStack(alignment: .leading, spacing: 4) {
                ForEach(Array(used.enumerated()), id: \.offset) { n, part in
                    partRow(part.name, part.tokens, colour: c.foreground) {
                        Circle().fill(tints[n % tints.count])
                    }
                }
                ForEach(context.parts.filter { $0.kind == "reserved" }, id: \.name) { part in
                    partRow("\(part.name), held back", part.tokens, colour: c.mutedForeground) {
                        Circle().strokeBorder(c.borderStrong, lineWidth: 1)
                    }
                }
                ForEach(context.parts.filter { $0.kind == "deferred" }, id: \.name) { part in
                    partRow("\(part.name), loaded when needed", part.tokens, colour: c.faintForeground) { Color.clear }
                }
            }
            if let at = context.autoCompactAt, at > 0 {
                Text("Summarises itself at \(TokenCount.short(at)).").opFont(.caption).foregroundStyle(c.faintForeground)
                    .padding(.top, 8)
            }
            if !context.memoryFiles.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    ForEach(context.memoryFiles, id: \.path) { file in
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            Text(verbatim: file.path).lineLimit(1).truncationMode(.head)
                                .frame(maxWidth: .infinity, alignment: .leading)
                            Text(TokenCount.short(file.tokens)).foregroundStyle(c.faintForeground)
                        }
                        .opFont(.monoSmall).foregroundStyle(c.mutedForeground)
                        .contextMenu { Button("Copy path", systemImage: "doc.on.doc") { UIPasteboard.general.string = file.path } }
                    }
                }
                .padding(.top, 8)
            }
            if let extras = TokenCount.extras(context) {
                Text(extras).opFont(.caption).foregroundStyle(c.faintForeground).padding(.top, 8)
            }
        }
    }

    private var bar: some View {
        GeometryReader { g in
            HStack(spacing: 0) {
                ForEach(Array(used.enumerated()), id: \.offset) { n, part in
                    Rectangle().fill(tints[n % tints.count])
                        .frame(width: max(part.tokens > 0 ? 1 : 0, g.size.width * CGFloat(part.tokens) / CGFloat(context.window)))
                }
                Spacer(minLength: 0)
            }
        }
        .frame(height: 6)
        .background(c.border)
        .clipShape(Capsule())
        .accessibilityElement()
        .accessibilityLabel("\(TokenCount.percent(used: context.used, window: context.window) ?? 0)% of the context window is used")
    }

    private func partRow<Dot: View>(_ name: String, _ tokens: Int, colour: Color, @ViewBuilder dot: () -> Dot) -> some View {
        HStack(spacing: 8) {
            dot().frame(width: 6, height: 6)
            Text(name).opFont(.callout).foregroundStyle(colour).lineLimit(1)
                .frame(maxWidth: .infinity, alignment: .leading)
            Text(TokenCount.short(tokens)).opFont(.mono).monospacedDigit()
                .foregroundStyle(colour == c.foreground ? c.mutedForeground : colour)
        }
        .accessibilityElement(children: .combine)
    }
}

struct ToolServerRow: View {
    let server: SessionMcpServer
    let canSignIn: Bool
    let sign: ToolServerSignIn?
    let signIn: () -> Void
    let retry: () -> Void
    let open: (URL) -> Void
    @Environment(\.op) private var c

    private var pending: Bool {
        guard let sign, sign.live, server.status != "connected" else { return false }
        if case .waiting(let url, _) = sign, url.isEmpty, server.status == "failed" { return false }
        return true
    }

    private var signURL: URL? {
        guard pending, case .waiting(let url, _) = sign, let link = URL(string: url), WebLink.allows(link) else { return nil }
        return link
    }

    private var busy: Bool { sign == .starting || sign == .reconnecting }

    private var tone: Color {
        if pending { return c.info }
        return switch ToolServerState.tone(server.status) {
        case .success: c.success
        case .info: c.info
        case .warning: c.warning
        case .danger: c.danger
        case .faint: c.faintForeground
        case .muted: c.mutedForeground
        }
    }

    private var label: String {
        if pending { return signURL != nil ? "Waiting for sign-in…" : "Connecting…" }
        return ToolServerState.label(server)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 8) {
                HStack(spacing: 8) {
                    Circle().fill(tone).frame(width: 6, height: 6)
                    Text(server.name).opFont(.callout).foregroundStyle(c.foreground).lineLimit(1)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    Text(busy ? (sign == .starting ? "Starting…" : "Reconnecting…") : label)
                        .opFont(server.status == "connected" && !pending ? .mono : .footnote)
                        .foregroundStyle(server.status == "connected" && !pending ? c.mutedForeground : tone)
                }
                .accessibilityElement(children: .combine)
                if let signURL {
                    Button("Open") { open(signURL) }.opStyle(.outline, size: .small)
                } else if canSignIn, ToolServerState.signable(server.status), !busy {
                    if server.signIn == true { Button("Sign in", action: signIn).opStyle(.outline, size: .small) }
                    Button("Retry", action: retry).opStyle(.ghost, size: .small)
                }
            }
            .frame(minHeight: 28)
            if let error = server.error, !pending {
                errorText(error)
            }
            if case .error(let message) = sign { errorText(message) }
        }
    }

    private func errorText(_ text: String) -> some View {
        Text(verbatim: text).opFont(.caption).foregroundStyle(c.danger)
            .padding(.leading, 14)
            .fixedSize(horizontal: false, vertical: true)
            .contextMenu { Button("Copy", systemImage: "doc.on.doc") { UIPasteboard.general.string = text } }
    }
}

private struct CopyButton: View {
    let text: String
    let label: String
    @State private var copied = false
    @Environment(\.op) private var c

    var body: some View {
        Button {
            UIPasteboard.general.string = text
            copied = true
            Task { try? await Task.sleep(for: .seconds(1.5)); copied = false }
        } label: {
            (copied ? OPIcon.check : OPIcon.copy).view(size: 12).foregroundStyle(c.mutedForeground)
                .contentShape(Rectangle().inset(by: -8))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(copied ? "Copied" : label)
        .sensoryFeedback(.success, trigger: copied) { _, now in now }
    }
}
