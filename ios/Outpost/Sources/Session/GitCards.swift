import OutpostModel
import OutpostTransport
import SwiftUI

struct CommitRef: Identifiable, Hashable {
    let sha: String
    var subject: String?
    var cwd: String?
    var id: String { sha }
}

/// A command made of git steps: a card for each step that changed the repository.
struct GitCards: View {
    let item: SessionItem
    let activities: [GitActivity]
    @Binding var open: Set<String>
    var onCommit: ((CommitRef) -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            ForEach(Array(activities.enumerated()), id: \.offset) { index, activity in
                GitCard(activity: activity, item: item, key: "\(item.id)#git\(index)", open: $open, onCommit: onCommit)
            }
        }
        .frame(maxWidth: OPSize.readable, alignment: .leading)
    }
}

struct GitCard: View {
    let activity: GitActivity
    let item: SessionItem
    let key: String
    @Binding var open: Set<String>
    let onCommit: ((CommitRef) -> Void)?
    @Environment(\.op) private var c

    private var a: GitActivity { activity }
    private var running: Bool { item.status == .running }
    private var expanded: Bool { open.contains(key) && !running }
    private var opens: Bool { a.opensCommit && onCommit != nil }
    private var command: String { item.text("command") ?? "" }
    private var output: String { item.text("output") ?? "" }

    private var tone: Color? {
        switch a.tone {
        case .ok: nil
        case .warn: c.warning
        case .danger: c.danger
        }
    }

    private var hasWords: Bool {
        (a.subject != nil && (a.op == .commit || a.op == .stash)) || a.from != nil || a.to != nil
    }

    private var errorUp: Bool { a.error != nil && !hasWords && (a.conflicts ?? []).isEmpty }

    private var icon: OPIcon {
        switch a.op {
        case .commit: .gitCommitHorizontal
        case .push: .arrowUp
        case .pull: .arrowDown
        case .switch: .gitBranch
        case .merge: .gitMerge
        case .rebase: .gitPullRequestArrow
        case .stash: a.label.contains("pop") || a.label.contains("apply") ? .layers : .archive
        case .tag: .tag
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            box
                .background(a.tone == .ok ? Color.clear : (tone ?? .clear).opacity(0.05),
                            in: RoundedRectangle(cornerRadius: OPRadius.md))
                .opBorder(a.tone == .ok ? c.border : (tone ?? c.border).opacity(0.3), radius: OPRadius.md)
                .padding(.horizontal, -6)
            if expanded {
                printed
                    .padding(.top, 4).padding(.leading, 6).padding(.bottom, 6)
                    .transition(.opacity)
            }
        }
        .contextMenu {
            Button("Copy command", systemImage: "doc.on.doc") { UIPasteboard.general.string = command }
            if !output.isEmpty {
                Button("Copy output", systemImage: "doc.on.doc") { UIPasteboard.general.string = output }
            }
            if let sha = a.sha {
                Button("Copy commit hash", systemImage: "number") { UIPasteboard.general.string = sha }
            }
        }
    }

    @ViewBuilder private var box: some View {
        if opens, let sha = a.sha {
            HStack(spacing: 0) {
                Button {
                    onCommit?(CommitRef(sha: sha, subject: a.subject, cwd: item.text("cwd")))
                } label: { content(chevron: false) }
                    .buttonStyle(.plain)
                    .accessibilityLabel("\(a.label) \(sha.prefix(7)): \(a.subject ?? "")")
                    .accessibilityHint("Shows what the commit changed")
                Rectangle().fill(c.border.opacity(0.6)).frame(width: 1)
                Button(action: toggle) {
                    chevronMark.frame(width: 44).frame(maxHeight: .infinity).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Command and output")
                .accessibilityValue(expanded ? "expanded" : "collapsed")
            }
            .fixedSize(horizontal: false, vertical: true)
        } else if !running {
            Button(action: toggle) { content(chevron: true) }
                .buttonStyle(.plain)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(spoken)
                .accessibilityValue(expanded ? "expanded" : "collapsed")
                .accessibilityAddTraits(.isButton)
        } else {
            content(chevron: false)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(spoken + ", running")
        }
    }

    private func toggle() {
        withAnimation(.easeInOut(duration: 0.15)) {
            if open.contains(key) { open.remove(key) } else { open.insert(key) }
        }
    }

    private var chevronMark: some View {
        OPIcon.chevronRight.view(size: 10).foregroundStyle(c.faintForeground)
            .rotationEffect(.degrees(expanded ? 90 : 0))
    }

    private func content(chevron: Bool) -> some View {
        HStack(alignment: .top, spacing: 8) {
            icon.view(size: 14).foregroundStyle(tone ?? c.mutedForeground).padding(.top, 1)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(a.label).opFont(.footnoteStrong).foregroundStyle(tone ?? c.foreground).lineLimit(1).fixedSize()
                    if errorUp, let error = a.error {
                        Text(error).opFont(.footnote).foregroundStyle(c.mutedForeground).lineLimit(1)
                    } else {
                        words
                    }
                    Spacer(minLength: 0)
                    if a.fresh && (a.op == .push || a.op == .switch) {
                        Text("New").opFont(.micro).foregroundStyle(c.info)
                            .padding(.horizontal, 4)
                            .opBorder(c.info.opacity(0.4), radius: OPRadius.xs)
                            .fixedSize()
                    }
                    if let sha = a.sha, a.op != .stash {
                        Text(sha.prefix(7)).opFont(.monoSmall).foregroundStyle(c.mutedForeground).fixedSize()
                    }
                    if running { StateWord(status: "running") }
                    if chevron { chevronMark }
                }
                meta
            }
        }
        .padding(.vertical, 6)
        .padding(.horizontal, 8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
    }

    private func ref(_ text: String) -> some View {
        Text(text).opFont(.monoCode).foregroundStyle(c.foreground).lineLimit(1)
    }

    @ViewBuilder private var joinerMark: some View {
        if a.joiner == .onto {
            Text("onto").opFont(.footnote).foregroundStyle(c.mutedForeground).fixedSize()
        } else {
            OPIcon.arrowRight.view(size: 10).foregroundStyle(c.faintForeground)
        }
    }

    @ViewBuilder private var words: some View {
        if let subject = a.subject, a.op == .commit || a.op == .stash {
            Text(subject).opFont(.footnote).foregroundStyle(c.foreground).lineLimit(1)
        } else if let from = a.from, let to = a.to {
            ref(from)
            joinerMark
            ref(to)
        } else if a.joiner == .onto, let to = a.to {
            joinerMark
            ref(to)
        } else if let one = a.to ?? a.from {
            ref(one)
        }
    }

    private enum Part: Hashable { case branch(String), range(String), note(String), size }

    private var parts: [Part] {
        var out: [Part] = []
        if let branch = a.branch { out.append(.branch(branch)) }
        if let range = a.range { out.append(.range(range)) }
        if let note = a.note { out.append(.note(note)) }
        if a.files != nil { out.append(.size) }
        return out
    }

    @ViewBuilder private var meta: some View {
        if let conflicts = a.conflicts, !conflicts.isEmpty {
            HStack(spacing: 4) {
                OPIcon.triangleAlert.view(size: 10).foregroundStyle(c.warning)
                (Text(conflicts.count == 1 ? "1 file: " : "\(conflicts.count) files: ")
                    + Text(conflicts.map(Self.base).joined(separator: ", ")).font(Font(OPFont.monoSmall.uiFont())))
                    .opFont(.caption).foregroundStyle(c.mutedForeground).lineLimit(1)
            }
        } else if !errorUp, let error = a.error {
            Text(error).opFont(.monoSmall).foregroundStyle(c.danger).lineLimit(1)
        } else if !parts.isEmpty {
            HStack(spacing: 6) {
                ForEach(Array(parts.enumerated()), id: \.offset) { index, part in
                    if index > 0 { Text("·").opFont(.caption).foregroundStyle(c.faintForeground) }
                    switch part {
                    case .branch(let branch):
                        Text(branch).opFont(.monoSmall).foregroundStyle(c.mutedForeground).lineLimit(1)
                    case .range(let range):
                        Text(range).opFont(.monoSmall).foregroundStyle(a.tone == .danger ? c.danger : c.mutedForeground).fixedSize()
                    case .note(let note):
                        Text(note).opFont(.caption).foregroundStyle(a.tone == .danger ? c.danger : c.mutedForeground).lineLimit(1)
                    case .size:
                        ChangeSize(files: a.files ?? 0, additions: a.additions ?? 0, deletions: a.deletions ?? 0).fixedSize()
                    }
                }
            }
        }
    }

    private static func base(_ path: String) -> String {
        path.split(separator: "/").last.map(String.init) ?? path
    }

    private var spoken: String {
        let head: String? = if errorUp { a.error } else if let s = a.subject, a.op == .commit || a.op == .stash { s }
            else if let from = a.from, let to = a.to { "\(from) \(a.joiner == .onto ? "onto" : "to") \(to)" }
            else if a.joiner == .onto, let to = a.to { "onto \(to)" } else { a.to ?? a.from }
        let second: String?
        if let conflicts = a.conflicts, !conflicts.isEmpty {
            second = "\(conflicts.count == 1 ? "1 file" : "\(conflicts.count) files"): \(conflicts.map(Self.base).joined(separator: ", "))"
        } else if !errorUp, let error = a.error {
            second = error
        } else {
            second = parts.map { part -> String in
                switch part {
                case .branch(let s), .range(let s), .note(let s): s
                case .size: "\(a.files == 1 ? "1 file" : "\(a.files ?? 0) files"), \(a.additions ?? 0) added, \(a.deletions ?? 0) removed"
                }
            }.joined(separator: ", ")
        }
        return [a.label, head, second].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", ")
    }

    @ViewBuilder private var printed: some View {
        let body = output.replacing(/^Exit code \d+\n/, with: "")
        let trimmed = body.hasSuffix("\n") ? String(body.dropLast()) : body
        let shown = trimmed.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "" : "\n\n" + trimmed
        VStack(alignment: .leading, spacing: 4) {
            CodeBlock(text: "$ " + command + shown)
            if item.body["outputTruncated"] == .bool(true) {
                Text("Only the end of the output is kept.").opFont(.footnote).foregroundStyle(c.mutedForeground)
            }
        }
    }
}

/// What one commit changed: its files, each opening to its diff.
struct CommitSheet: View {
    let commit: CommitRef
    let load: () async -> CommitChanges?
    let fileDiff: (String) async -> String
    @State private var changes: CommitChanges?
    @State private var missing = false
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    var body: some View {
        NavigationStack {
            Group {
                if let changes {
                    if changes.files.isEmpty {
                        message("This commit changed no files.")
                    } else {
                        ScrollView {
                            LazyVStack(spacing: 0) {
                                ForEach(changes.files) { file in
                                    ChangeRow(file: file, stamp: 0, diff: { path in
                                        if let known = changes.known(file) { return known }
                                        return await fileDiff(path)
                                    }, read: nil)
                                    Rectangle().fill(c.border).frame(height: 1)
                                }
                            }
                        }
                    }
                } else if missing {
                    message("This commit isn’t in the session’s repository.")
                } else {
                    message("Reading…")
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
            .background(c.background)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .principal) {
                    VStack(spacing: 0) {
                        HStack(spacing: 8) {
                            (Text("Commit ") + Text(commit.sha.prefix(7)).font(Font(OPFont.mono.uiFont())))
                                .opFont(.bodyStrong).foregroundStyle(c.foreground)
                            if let changes {
                                ChangeSize(files: changes.files.count, additions: changes.additions, deletions: changes.deletions)
                            }
                        }
                        if let subject = commit.subject {
                            Text(subject).opFont(.caption).foregroundStyle(c.mutedForeground).lineLimit(1)
                        }
                    }
                    .frame(maxWidth: 260)
                    .accessibilityElement(children: .combine)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") { dismiss() }.tint(c.accent)
                }
            }
        }
        .task(id: commit) {
            changes = await load()
            missing = changes == nil
        }
    }

    private func message(_ text: String) -> some View {
        Text(text).opFont(.body).foregroundStyle(c.mutedForeground)
            .multilineTextAlignment(.center)
            .frame(maxWidth: .infinity).padding(.vertical, 32).padding(.horizontal, 16)
    }
}
