import OutpostTransport
import SwiftUI

/// "Choose a repository": the account's recently pushed GitHub repositories, or those matching the search.
struct GitHubRepoPicker: View {
    let model: NewSessionModel
    let onChoose: (GitHubRepo) -> Void
    @Environment(\.op) private var c
    @State private var query = ""
    @State private var repos: [GitHubRepo]?
    @State private var error: String?
    @FocusState private var searching: Bool

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                if let error {
                    note(error, danger: true)
                } else if let repos {
                    if repos.isEmpty { note("None found", danger: false) }
                    ForEach(repos) { repo in
                        row(repo)
                        Rectangle().fill(c.border).frame(height: 1)
                    }
                } else {
                    ProgressView().controlSize(.small).frame(maxWidth: .infinity).padding(.top, 24)
                }
            }
            .padding(.horizontal, 16)
        }
        .scrollDismissesKeyboard(.interactively)
        .safeAreaInset(edge: .top, spacing: 0) { searchBar }
        .background(c.background)
        .navigationTitle("Choose a repository")
        .navigationBarTitleDisplayMode(.inline)
        .task(id: query) {
            if !query.isEmpty { try? await Task.sleep(for: .milliseconds(300)) }
            guard !Task.isCancelled else { return }
            await load()
        }
        .onAppear { searching = true }
    }

    private func load() async {
        let asked = query.trimmingCharacters(in: .whitespaces)
        do {
            let list = try await model.repos(matching: asked)
            guard asked == query.trimmingCharacters(in: .whitespaces) else { return }
            repos = list
            error = nil
        } catch {
            guard !(error is CancellationError) else { return }
            self.error = MCPAccess.refusal(error)
        }
    }

    private var searchBar: some View {
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass").font(.system(size: 12)).foregroundStyle(c.faintForeground)
            TextField("", text: $query, prompt: Text("Search").foregroundStyle(c.faintForeground))
                .opFont(.monoSmall).foregroundStyle(c.foreground)
                .textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.asciiCapable)
                .submitLabel(.search)
                .focused($searching)
                .accessibilityLabel("Search repositories")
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
