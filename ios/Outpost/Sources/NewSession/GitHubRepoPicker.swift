import OutpostTransport
import SwiftUI

/// "Choose a repository": the account's recently pushed GitHub repositories, as the server lists them.
/// The filter narrows that list here; GitHub's search is rate limited, so typing never asks it.
struct GitHubRepoPicker: View {
    let model: NewSessionModel
    let onChoose: (GitHubRepo) -> Void
    @Environment(\.op) private var c
    @State private var repos: [GitHubRepo]?
    @State private var error: String?
    @State private var filter = ""

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                if let error {
                    note(error, danger: true)
                } else if let repos {
                    let shown = Self.matching(repos, filter)
                    if shown.isEmpty { note("None found", danger: false) }
                    ForEach(shown) { repo in
                        row(repo)
                        Rectangle().fill(c.border).frame(height: 1)
                    }
                } else {
                    ProgressView().controlSize(.small).frame(maxWidth: .infinity).padding(.top, 24)
                }
            }
            .padding(.horizontal, 16)
        }
        .refreshable { await load() }
        .scrollDismissesKeyboard(.interactively)
        .safeAreaInset(edge: .top, spacing: 0) { filterBar }
        .background(c.background)
        .navigationTitle("Choose a repository")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
    }

    private func load() async {
        do {
            repos = try await model.repos()
            error = nil
        } catch {
            guard !(error is CancellationError) else { return }
            self.error = MCPAccess.refusal(error)
        }
    }

    nonisolated static func matching(_ repos: [GitHubRepo], _ filter: String) -> [GitHubRepo] {
        let words = filter.lowercased().split(whereSeparator: \.isWhitespace)
        guard !words.isEmpty else { return repos }
        return repos.filter { repo in words.allSatisfy { repo.fullName.lowercased().contains($0) } }
    }

    private var filterBar: some View {
        HStack(spacing: 8) {
            Image(systemName: "line.3.horizontal.decrease").font(.system(size: 12)).foregroundStyle(c.faintForeground)
            TextField("", text: $filter, prompt: Text("Filter").foregroundStyle(c.faintForeground))
                .opFont(.monoSmall).foregroundStyle(c.foreground)
                .textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.asciiCapable)
                .submitLabel(.done)
                .accessibilityLabel("Filter repositories")
        }
        .padding(.horizontal, 16).padding(.vertical, 10)
        .background(c.background)
        .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
    }

    private func row(_ repo: GitHubRepo) -> some View {
        let chosen = repo.fullName == model.githubRepo
        return Button { onChoose(repo) } label: {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(repo.fullName).opFont(.monoSmall).foregroundStyle(c.foreground).lineLimit(1).truncationMode(.middle)
                    if let description = repo.description, !description.isEmpty {
                        Text(description).opFont(.caption).foregroundStyle(c.mutedForeground).lineLimit(1)
                    }
                }
                Spacer(minLength: 8)
                if repo.private {
                    Image(systemName: "lock").font(.system(size: 10)).foregroundStyle(c.faintForeground)
                        .accessibilityLabel("Private")
                }
                if chosen { OPIcon.check.view(size: 12).foregroundStyle(c.accent) }
            }
            .padding(.vertical, 10)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(chosen ? .isSelected : [])
    }

    private func note(_ text: String, danger: Bool) -> some View {
        Text(text).opFont(.footnote).foregroundStyle(danger ? c.danger : c.mutedForeground).padding(.vertical, 12)
    }
}
