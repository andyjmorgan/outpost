import SwiftUI

/// "Start from": the repository's branches, its default pinned above the rest, narrowed by a filter.
struct BranchPicker: View {
    let branches: [String]
    let chosen: String
    let onChoose: (String) -> Void
    @Environment(\.op) private var c
    @State private var filter = ""

    var body: some View {
        let (pinned, rest) = Self.split(branches, filter)
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                if let pinned {
                    row(pinned, note: "Default")
                    Rectangle().fill(c.border).frame(height: 1).padding(.bottom, rest.isEmpty ? 0 : 12)
                }
                ForEach(rest, id: \.self) { branch in
                    row(branch, note: nil)
                    Rectangle().fill(c.border).frame(height: 1)
                }
                if pinned == nil, rest.isEmpty {
                    Text("None found").opFont(.footnote).foregroundStyle(c.mutedForeground).padding(.vertical, 12)
                }
            }
            .padding(.horizontal, 16)
        }
        .scrollDismissesKeyboard(.interactively)
        .safeAreaInset(edge: .top, spacing: 0) { filterBar }
        .background(c.background)
        .navigationTitle("Start from")
        .navigationBarTitleDisplayMode(.inline)
    }

    /// The default branch (listed first by the server) when it matches, then the other matches.
    nonisolated static func split(_ branches: [String], _ filter: String) -> (String?, [String]) {
        let words = filter.lowercased().split(whereSeparator: \.isWhitespace)
        let matches = { (branch: String) in words.allSatisfy { branch.lowercased().contains($0) } }
        guard let first = branches.first else { return (nil, []) }
        return (matches(first) ? first : nil, branches.dropFirst().filter(matches))
    }

    private var filterBar: some View {
        HStack(spacing: 8) {
            Image(systemName: "line.3.horizontal.decrease").font(.system(size: 12)).foregroundStyle(c.faintForeground)
            TextField("", text: $filter, prompt: Text("Filter").foregroundStyle(c.faintForeground))
                .opFont(.monoSmall).foregroundStyle(c.foreground)
                .textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.asciiCapable)
                .submitLabel(.done)
                .accessibilityLabel("Filter branches")
        }
        .padding(.horizontal, 16).padding(.vertical, 10)
        .background(c.background)
        .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
    }

    private func row(_ branch: String, note: String?) -> some View {
        let isChosen = branch == chosen
        return Button { onChoose(branch) } label: {
            HStack(spacing: 8) {
                Text(branch).opFont(.monoSmall).foregroundStyle(c.foreground).lineLimit(1).truncationMode(.middle)
                if let note { Text(note).opFont(.caption).foregroundStyle(c.faintForeground) }
                Spacer(minLength: 8)
                if isChosen { OPIcon.check.view(size: 12).foregroundStyle(c.accent) }
            }
            .padding(.vertical, 10)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(isChosen ? .isSelected : [])
    }
}
