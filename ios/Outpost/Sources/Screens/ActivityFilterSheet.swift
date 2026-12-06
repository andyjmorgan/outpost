import OutpostModel
import SwiftUI

/// Choices are a draft until Show; Cancel or a swipe down drops them.
struct ActivityFilterSheet: View {
    let rows: [ActivityRow]
    let hosts: [ActivityHost]
    let applied: ActivityFilter
    let apply: (ActivityFilter) -> Void
    @State private var draft: ActivityFilter
    @State private var query = ""
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    init(rows: [ActivityRow], hosts: [ActivityHost], applied: ActivityFilter, apply: @escaping (ActivityFilter) -> Void) {
        self.rows = rows
        self.hosts = hosts
        self.applied = applied
        self.apply = apply
        _draft = State(initialValue: applied)
    }

    var body: some View {
        let options = ActivityFilter.options(rows, hosts: hosts, selected: draft)
        let count = draft.apply(rows).count
        NavigationStack {
            List {
                section("Machines", matching(options.machines), \.machines)
                section("GitHub repositories", matching(options.repositories), \.repositories)
                if !draft.isEmpty {
                    Section {
                        Button("Reset All", role: .destructive) { draft = ActivityFilter() }
                            .frame(maxWidth: .infinity)
                            .listRowBackground(c.card)
                    }
                }
            }
            .scrollContentBackground(.hidden)
            .background(c.background)
            .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "Filter")
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
            .navigationTitle("Filter")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Show \(count)") { apply(draft); dismiss() }.disabled(count == 0)
                }
            }
        }
        .presentationDetents([.medium, .large])
    }

    private func matching(_ options: [ActivityFilter.Option]) -> [ActivityFilter.Option] {
        let words = query.lowercased().split(whereSeparator: \.isWhitespace)
        return options.filter { o in words.allSatisfy { "\(o.label) \(o.detail ?? "") \(o.id)".lowercased().contains($0) } }
    }

    @ViewBuilder
    private func section(_ title: String, _ options: [ActivityFilter.Option], _ key: WritableKeyPath<ActivityFilter, Set<String>>) -> some View {
        if !options.isEmpty {
            Section(title) {
                ForEach(options) { option in
                    let on = draft[keyPath: key].contains(option.id)
                    Button {
                        if on { draft[keyPath: key].remove(option.id) } else { draft[keyPath: key].insert(option.id) }
                    } label: {
                        HStack(spacing: 8) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(option.label).opFont(.footnote).foregroundStyle(c.foreground).lineLimit(1)
                                if let detail = option.detail {
                                    Text(detail).opFont(.caption).foregroundStyle(c.mutedForeground).lineLimit(1)
                                }
                            }
                            Spacer(minLength: 8)
                            if on { OPIcon.check.view(size: 12).foregroundStyle(c.accent) }
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .listRowBackground(c.card)
                    .accessibilityAddTraits(on ? .isSelected : [])
                }
            }
        }
    }
}
