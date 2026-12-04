import OutpostModel
import OutpostTransport
import SwiftUI

/// Shown in place of the conversation while the machine prepares a new worktree; turns into an
/// editable draft when setup is cancelled or fails.
/// A fast setup would only flash: once it finishes, its last moment holds as "Starting session" before the conversation.
/// A cancelled or failed setup never clears, so it is never held.
struct HeldPreparation<Content: View>: View {
    let prep: SessionPreparation?
    @ViewBuilder let content: (SessionPreparation?) -> Content
    @State private var held: SessionPreparation?
    @State private var release: Task<Void, Never>?

    static var hold: Duration { .seconds(2.5) }

    var body: some View {
        VStack(spacing: 0) { content(prep ?? held) }
            .animation(.easeInOut(duration: 0.2), value: prep == nil && held == nil)
            .onChange(of: prep) { old, new in
                if new != nil {
                    release?.cancel()
                    held = nil
                    return
                }
                guard let old, !["cancelled", "failed"].contains(old.phase) else { return }
                var finished = old
                finished.phase = .finalizing
                finished.operation = nil
                finished.done = nil
                finished.total = nil
                held = finished
                release = Task {
                    try? await Task.sleep(for: Self.hold)
                    if !Task.isCancelled { held = nil }
                }
            }
    }
}

struct WorktreeSetup: View {
    let prep: SessionPreparation
    let model: SessionScreenModel
    var preview = false
    var connected = true
    @Environment(\.op) private var c
    @Environment(AppNavigation.self) private var navigation: AppNavigation?
    @State private var confirmCancel = false
    @State private var busy = false
    @State private var reviewed = false
    @State private var branch = ""
    @State private var source = ""
    @State private var text = ""
    @State private var draftLoaded = false
    @State private var images = 0
    @State private var draftError: String?
    @State private var cancelledAt: String?

    private var stopped: Bool { ["cancelled", "failed"].contains(prep.phase) }
    private var published: Bool { prep.from.hasPrefix("published ") }
    private var upstream: String { String(prep.from.dropFirst("published ".count)) }
    private var branchTaken: Bool { prep.phase == "failed" && (prep.error ?? "").contains("already a worktree") }

    /// `name-2`, or the next number when the name already ends in one.
    static func nextBranch(_ name: String) -> String {
        if let dash = name.lastIndex(of: "-"), let n = Int(name[name.index(after: dash)...]), n > 0 {
            return "\(name[..<dash])-\(n + 1)"
        }
        return name + "-2"
    }

    private var canAct: Bool { (model.canSteer || preview) && !busy }

    private var title: String {
        if prep.phase == "cancelled" || reviewed { return "Worktree draft" }
        if prep.phase == "failed" { return prep.fetchFailed == true ? "Couldn't fetch \(upstream)" : "Worktree setup failed" }
        return "Preparing worktree"
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                header
                if stopped { draft } else { running }
                if let error = model.error ?? draftError {
                    Text(error).opFont(.footnote).foregroundStyle(c.danger)
                }
            }
            .padding(16)
            .frame(maxWidth: 448, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Worktree setup")
        .onAppear {
            branch = branchTaken ? Self.nextBranch(prep.branch) : prep.branch
            source = prep.from
        }
        .task(id: prep.attempt + prep.phase.rawValue) { await loadDraft() }
        .onChange(of: prep.phase) { _, phase in
            if phase == "failed" { UINotificationFeedbackGenerator().notificationOccurred(.error) }
            AccessibilityNotification.Announcement(title).post()
        }
        .confirmationDialog("Cancel worktree setup?", isPresented: $confirmCancel, titleVisibility: .visible) {
            Button("Cancel setup", role: .destructive) {
                UINotificationFeedbackGenerator().notificationOccurred(.warning)
                cancelledAt = activeStep
                Task {
                    busy = true
                    if !preview { _ = await model.cancelSetup(attempt: prep.attempt) }
                    busy = false
                }
            }
            Button("Keep preparing", role: .cancel) {}
        } message: {
            Text("Outpost cleans up the unfinished checkout and keeps your first prompt as a draft.")
        }
    }

    private var header: some View {
        HStack(spacing: 10) {
            Image(systemName: "arrow.triangle.branch").font(.system(size: 14)).foregroundStyle(c.mutedForeground)
            VStack(alignment: .leading, spacing: 1) {
                Text(title).opFont(.bodyStrong).foregroundStyle(c.foreground)
                Text(model.hostname ?? "the host").opFont(.caption).foregroundStyle(c.mutedForeground)
            }
        }
    }

    // MARK: Running

    private var steps: [String] { (published ? ["Fetch \(upstream)"] : []) + ["Check out files", "Start session"] }

    private var activeStep: String {
        if prep.phase == "cancelling", let cancelledAt { return cancelledAt }
        switch prep.phase {
        case "finalizing": return steps[steps.count - 1]
        case "checkout": return steps[steps.count - 2]
        default: return steps[0]
        }
    }

    @ViewBuilder private var running: some View {
        HStack {
            Text("Branch").opFont(.footnote).foregroundStyle(c.mutedForeground)
            Spacer(minLength: 8)
            Text(prep.branch).opFont(.monoSmall).foregroundStyle(c.foreground).lineLimit(1).truncationMode(.middle)
        }
        .padding(.vertical, 8)
        .overlay(alignment: .top) { Rectangle().fill(c.border).frame(height: 1) }
        .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
        VStack(alignment: .leading, spacing: 14) {
            let active = steps.firstIndex(of: activeStep) ?? 0
            ForEach(Array(steps.enumerated()), id: \.offset) { index, step in
                stepRow(step, state: index < active ? .done : index == active ? .active : .waiting)
            }
        }
        statusLine
        HStack {
            Button("Cancel setup") { confirmCancel = true }
                .opStyle(.dangerOutline, size: .small)
                .disabled(!canAct || ["finalizing", "cancelling"].contains(prep.phase))
            Spacer(minLength: 0)
            if navigation != nil {
                Button("Activity") { navigation?.show(.activity); navigation?.path = [] }
                    .opStyle(.outline, size: .small)
            }
        }
    }

    private enum StepState { case done, active, waiting }

    private func stepRow(_ step: String, state: StepState) -> some View {
        HStack(alignment: .top, spacing: 10) {
            Group {
                switch state {
                case .done: OPIcon.check.view(size: 12).foregroundStyle(c.success)
                case .active:
                    if connected { ProgressView().controlSize(.mini).tint(c.accent) } else {
                        Image(systemName: "circle").font(.system(size: 11)).foregroundStyle(c.faintForeground)
                    }
                case .waiting: Image(systemName: "circle").font(.system(size: 11)).foregroundStyle(c.faintForeground)
                }
            }
            .frame(width: 14, height: 16)
            VStack(alignment: .leading, spacing: 4) {
                HStack {
                    Text(step).opFont(.footnoteMedium).foregroundStyle(state == .waiting ? c.mutedForeground : c.foreground)
                    Spacer(minLength: 0)
                    if state == .active, let pct = percent, prep.phase != "cancelling" {
                        Text("\(pct)%").opFont(.monoSmall).monospacedDigit().foregroundStyle(c.mutedForeground)
                    }
                }
                if state == .active {
                    if let done = prep.done, let total = prep.total, total > 0, prep.phase != "cancelling" {
                        ProgressView(value: Double(done), total: Double(total)).tint(c.accent)
                            .accessibilityLabel(prep.operation ?? step)
                            .accessibilityValue("\(percent ?? 0) percent")
                    }
                    Text(detail).opFont(.caption).foregroundStyle(c.mutedForeground)
                } else if state == .done, published, step == steps[0], let commit = prep.commit {
                    Text("Fetched commit \(commit.prefix(7))").opFont(.caption).foregroundStyle(c.mutedForeground)
                }
            }
        }
    }

    private var percent: Int? {
        guard let done = prep.done, let total = prep.total, total > 0 else { return nil }
        return done * 100 / total
    }

    private var detail: String {
        if prep.phase == "cancelling" { return "Cleaning up the unfinished checkout…" }
        if let op = prep.operation, let done = prep.done, let total = prep.total {
            return "\(op) · \(done.formatted()) of \(total.formatted())"
        }
        switch prep.phase {
        case "clone": return prep.github.map { "Cloning \($0)…" } ?? "Cloning…"
        case "fetch": return "Fetching…"
        case "import": return "Importing objects…"
        case "checkout": return "Checking out files…"
        case "finalizing": return "Starting session…"
        default: return "Preparing worktree…"
        }
    }

    private var statusLine: some View {
        TimelineView(.periodic(from: .now, by: 1)) { context in
            let started = Timestamp.parse(prep.startedAt) ?? context.date
            let reported = Timestamp.parse(prep.reportedAt) ?? context.date
            let quiet = context.date.timeIntervalSince(reported)
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Image(systemName: "clock").font(.system(size: 11))
                if connected {
                    Text("\(Self.elapsed(context.date.timeIntervalSince(started))) elapsed").opFont(.footnoteMedium)
                        .foregroundStyle(c.foreground)
                    Text(quiet >= 120 ? "No Git progress for \(Self.elapsed(quiet))" : "Continues if you leave")
                        .opFont(.caption).foregroundStyle(c.mutedForeground)
                } else {
                    Text("Reconnecting…").opFont(.footnoteMedium).foregroundStyle(c.foreground)
                    Text("Last report \(reported.formatted(.relative(presentation: .named)))")
                        .opFont(.caption).foregroundStyle(c.mutedForeground)
                }
            }
            .foregroundStyle(c.mutedForeground)
        }
    }

    static func elapsed(_ seconds: TimeInterval) -> String {
        let s = max(0, Int(seconds))
        return s < 60 ? "\(s)s" : "\(s / 60)m \(String(format: "%02d", s % 60))s"
    }

    // MARK: Draft

    @ViewBuilder private var draft: some View {
        if prep.phase == "cancelled" {
            Text("Setup cancelled. Your first prompt is saved.").opFont(.footnote).foregroundStyle(c.mutedForeground)
        } else if !reviewed, let error = prep.error {
            Text(error).opFont(.footnote).foregroundStyle(c.danger)
            if branchTaken {
                Text("Retry uses a new branch name.").opFont(.footnote).foregroundStyle(c.mutedForeground)
            }
        }
        VStack(alignment: .leading, spacing: 0) {
            field("Branch") {
                TextField("", text: $branch).opFont(.monoSmall).foregroundStyle(c.foreground)
                    .multilineTextAlignment(.trailing)
                    .textInputAutocapitalization(.never).autocorrectionDisabled()
            }
            Rectangle().fill(c.border).frame(height: 1)
            field("Start from") {
                Menu {
                    Picker("Start from", selection: $source) {
                        Text(published ? "Published \(upstream)" : (prep.from.isEmpty ? "HEAD" : prep.from)).tag(prep.from)
                        if published { Text("Local main").tag("main") }
                    }
                    .pickerStyle(.inline)
                } label: {
                    HStack(spacing: 4) {
                        Text(source == "main" && published ? "Local main" : published ? "Published \(upstream)" : (source.isEmpty ? "HEAD" : source))
                            .opFont(.monoSmall).lineLimit(1)
                        Image(systemName: "chevron.up.chevron.down").font(.system(size: 9))
                    }
                    .foregroundStyle(c.foreground)
                }
                .onChange(of: source) { _, value in if value != prep.from { reviewed = true } }
            }
            Rectangle().fill(c.border).frame(height: 1)
        }
        .disabled(!canAct)
        TextField("", text: $text, prompt: Text("First prompt").foregroundStyle(c.faintForeground), axis: .vertical)
            .lineLimit(3...8)
            .opFont(.footnote).foregroundStyle(c.foreground)
            .padding(.horizontal, 10).padding(.vertical, 8)
            .background(c.elevated, in: RoundedRectangle(cornerRadius: OPRadius.md))
            .opBorder(c.border, radius: OPRadius.md)
            .disabled(!canAct || !draftLoaded)
        if images > 0 {
            Text("\(images) attached").opFont(.caption).foregroundStyle(c.mutedForeground)
        }
        HStack(spacing: 6) {
            Spacer(minLength: 0)
            if prep.phase == "failed", prep.fetchFailed == true, !reviewed {
                Button("Use local main") { source = "main"; reviewed = true }
                    .opStyle(.outline, size: .small).disabled(!canAct)
            }
            Button(retryLabel) { retry() }
                .opStyle(.accentOutline, size: .small)
                .disabled(!canAct || !draftLoaded || branch.trimmingCharacters(in: .whitespaces).isEmpty)
                .keyboardShortcut(.return, modifiers: .command)
        }
    }

    private func field<V: View>(_ label: String, @ViewBuilder value: () -> V) -> some View {
        HStack(spacing: 10) {
            Text(label).opFont(.footnote).foregroundStyle(c.mutedForeground)
            Spacer(minLength: 8)
            value()
        }
        .frame(minHeight: 36)
    }

    private var retryLabel: String {
        if reviewed || prep.phase == "cancelled" { return "Create" }
        return prep.fetchFailed == true ? "Retry fetch" : "Retry"
    }

    private func retry() {
        guard !preview else { return }
        Task {
            busy = true
            _ = await model.retrySetup(attempt: prep.attempt, branch: branch.trimmingCharacters(in: .whitespaces),
                                       from: source, text: draftLoaded ? text : nil)
            busy = false
        }
    }

    private func loadDraft() async {
        guard stopped, !draftLoaded else { return }
        if preview { draftLoaded = true; return }
        do {
            let d = try await model.worktreeDraft()
            if text.isEmpty { text = d.text }
            images = d.images.count
            draftLoaded = true
        } catch {
            draftError = SessionScreenModel.describe(error)
        }
    }
}
