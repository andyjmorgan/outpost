import OutpostModel
import OutpostTransport
import SwiftUI

struct SessionRepositoryChip: View {
    let repository: SessionRepository
    var full = false
    var compact = false
    @Environment(\.op) private var c

    var body: some View {
        let identity = repository.github ?? repository.root ?? ""
        let label = full ? identity : identity.split(separator: "/").last.map(String.init) ?? identity
        HStack(spacing: 4) {
            (repository.github == nil ? OPIcon.folderGit2 : OPIcon.github).view(size: 12)
            Text(verbatim: label).opFont(.footnote).lineLimit(1).truncationMode(.middle)
        }
        .foregroundStyle(c.mutedForeground)
        .padding(.horizontal, compact ? 0 : 5).padding(.vertical, compact ? 0 : 1)
        .overlay { if !compact { RoundedRectangle(cornerRadius: 4).strokeBorder(c.border) } }
        .accessibilityLabel(identity)
    }
}

struct SessionPullRequestChip: View {
    let pull: SessionPullRequest
    var repoLabel: String?
    var compact = false
    @Environment(\.op) private var c

    private var style: (icon: OPIcon, color: Color) {
        switch pull.state {
        case .merged: (.gitMerge, c.plum)
        case .open: (.gitPullRequestArrow, c.successStrong)
        case .closed: (.symbol("xmark.circle"), c.dangerStrong)
        case .draft: (.circleDashed, c.mutedForeground)
        case .unknown, .unrecognized: (.symbol("questionmark.circle"), c.mutedForeground)
        }
    }

    var body: some View {
        let style = self.style
        let label = "Pull request \(pull.number), \(pull.state.rawValue), \(pull.repo)"
        HStack(spacing: 4) {
            style.icon.view(size: 12)
            if let repoLabel {
                Text(verbatim: repoLabel).lineLimit(1).truncationMode(.middle)
            }
            Text(verbatim: "#\(pull.number)").fixedSize()
        }
        .opFont(.footnote).foregroundStyle(style.color)
        .padding(.horizontal, compact ? 4 : 5).padding(.vertical, compact ? 0 : 1)
        .background(style.color.opacity(0.10), in: RoundedRectangle(cornerRadius: 4))
        .overlay { if !compact { RoundedRectangle(cornerRadius: 4).strokeBorder(style.color.opacity(0.30)) } }
        .accessibilityLabel(label)
        .help(label)
    }
}

extension ActivityRow {
    var shortFolder: String {
        if let branch = session.preparation?.branch { return branch }
        guard folder != "~" else { return "" }
        let base = folder.components(separatedBy: "/.claude/worktrees/")[0]
        return base.split(separator: "/").last.map(String.init) ?? base
    }
}

struct ActivityRepositoryChips: View {
    let row: ActivityRow
    var compact = false

    @ViewBuilder private var chips: some View {
        let repo = row.session.repositories?.first
        if let repo { SessionRepositoryChip(repository: repo, compact: compact) }
        if let pull = row.session.pullRequests?.last {
            let otherRepo = pull.repo.lowercased() == repo?.github?.lowercased() ? nil : pull.repo
            let name = otherRepo?.split(separator: "/").last.map(String.init)
            let firstName = repo?.github?.split(separator: "/").last.map(String.init)
            SessionPullRequestChip(pull: pull, repoLabel: compact && name?.lowercased() != firstName?.lowercased() ? name : otherRepo, compact: compact)
        }
    }

    var body: some View {
        if compact {
            HStack(spacing: 4) { chips }
        } else {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 4) { chips }.fixedSize()
                VStack(alignment: .leading, spacing: 3) { chips }
            }
        }
    }
}

struct ActivityLocation: View {
    let row: ActivityRow
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 5) {
            Text(row.stale ? "Reconnecting…" : row.machine).lineLimit(1)
            if row.session.repositories?.first != nil || row.session.pullRequests?.last != nil {
                Text("·")
                ActivityRepositoryChips(row: row, compact: true)
            } else if !row.shortFolder.isEmpty {
                Text("·")
                Text(verbatim: row.shortFolder).lineLimit(1).truncationMode(.middle)
            }
        }
        .opFont(.footnote).foregroundStyle(c.mutedForeground)
    }
}
