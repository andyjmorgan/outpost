import OutpostModel
import OutpostTransport
import SwiftUI

struct SessionRepositoryChip: View {
    let repository: SessionRepository
    var full = false
    @Environment(\.op) private var c

    var body: some View {
        let identity = repository.github ?? repository.root ?? ""
        let label = full ? identity : identity.split(separator: "/").last.map(String.init) ?? identity
        HStack(spacing: 4) {
            (repository.github == nil ? OPIcon.folderGit2 : OPIcon.github).view(size: 12)
            Text(verbatim: label).opFont(.footnote).lineLimit(1).truncationMode(.middle)
        }
        .foregroundStyle(c.mutedForeground)
        .padding(.horizontal, 5).padding(.vertical, 1)
        .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(c.border))
        .accessibilityLabel(identity)
    }
}

struct SessionPullRequestChip: View {
    let pull: SessionPullRequest
    var showRepo = false
    @Environment(\.op) private var c

    private var color: Color {
        switch pull.state {
        case "merged": c.plum
        case "open": c.success
        case "closed": c.danger
        default: c.mutedForeground
        }
    }

    var body: some View {
        HStack(spacing: 4) {
            (pull.state == "merged" ? OPIcon.gitMerge : OPIcon.gitPullRequestArrow).view(size: 12)
            if showRepo {
                Text(verbatim: pull.repo).lineLimit(1).truncationMode(.middle)
            }
            Text(verbatim: "#\(pull.number) \(pull.state.capitalized)").fixedSize()
        }
        .opFont(.footnote).foregroundStyle(color)
        .padding(.horizontal, 5).padding(.vertical, 1)
        .overlay(RoundedRectangle(cornerRadius: 4).strokeBorder(c.border))
        .accessibilityLabel("Pull request \(pull.number), \(pull.state), \(pull.repo)")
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

    @ViewBuilder private var chips: some View {
        let repo = row.session.repositories?.first
        if let repo { SessionRepositoryChip(repository: repo) }
        if let pull = row.session.pullRequests?.last {
            SessionPullRequestChip(pull: pull, showRepo: pull.repo.lowercased() != repo?.github?.lowercased())
        }
    }

    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 4) { chips }.fixedSize()
            VStack(alignment: .leading, spacing: 3) { chips }
        }
    }
}

struct ActivityLocation: View {
    let row: ActivityRow
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 5) {
                Text(row.stale ? "Reconnecting…" : row.machine).lineLimit(1)
                if row.session.pullRequests?.last == nil {
                    if let repo = row.session.repositories?.first {
                        Text("·")
                        SessionRepositoryChip(repository: repo)
                    } else if !row.shortFolder.isEmpty {
                        Text("·")
                        Text(verbatim: row.shortFolder).lineLimit(1).truncationMode(.middle)
                    }
                }
            }
            if row.session.pullRequests?.last != nil {
                ActivityRepositoryChips(row: row)
            }
        }
        .opFont(.footnote).foregroundStyle(c.mutedForeground)
    }
}
