import SwiftUI

struct BranchPicker: View {
    let options: [(value: String, label: String)]
    let chosen: String
    var pinnedNote: String?
    let onChoose: (String) -> Void
    @Environment(\.op) private var c
    @State private var filter = ""

    var body: some View {
        let shown = Self.matching(options, filter)
        List {
            ForEach(Array(shown.enumerated()), id: \.element.value) { index, option in
                Button {
                    onChoose(option.value)
                } label: {
                    HStack(spacing: 8) {
                        Text(option.label).opFont(.monoSmall).foregroundStyle(c.foreground).lineLimit(1).truncationMode(.middle)
                        if index == 0, option.value == options.first?.value, let pinnedNote {
                            Text(pinnedNote).opFont(.caption).foregroundStyle(c.faintForeground)
                        }
                        Spacer(minLength: 8)
                        if option.value == chosen { OPIcon.check.view(size: 12).foregroundStyle(c.accent) }
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .listRowBackground(c.background)
                .listRowSeparatorTint(c.border)
                .listRowSeparator(index == 0 ? .hidden : .automatic, edges: .top)
                .accessibilityAddTraits(option.value == chosen ? .isSelected : [])
            }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .background(c.background)
        .scrollDismissesKeyboard(.interactively)
        .overlay {
            if shown.isEmpty { ContentUnavailableView.search(text: filter) }
        }
        .searchable(text: $filter, placement: .navigationBarDrawer(displayMode: .always), prompt: "Filter branches")
        .textInputAutocapitalization(.never)
        .autocorrectionDisabled()
        .navigationTitle("Start from")
        .navigationBarTitleDisplayMode(.inline)
    }

    nonisolated static func matching(_ options: [(value: String, label: String)], _ filter: String) -> [(value: String, label: String)] {
        let words = filter.lowercased().split(whereSeparator: \.isWhitespace)
        return options.filter { option in words.allSatisfy { option.label.lowercased().contains($0) } }
    }
}
