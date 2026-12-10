import OutpostModel
import SwiftUI

/// Choices are a draft until Show; Cancel or a swipe down drops them.
struct ActivityFilterSheet: View {
    let rows: [ActivityRow]
    let hosts: [ActivityHost]
    let applied: ActivityFilter
    let isFlagged: (ActivityRow) -> Bool
    let apply: (ActivityFilter) -> Void
    @State private var draft: ActivityFilter
    @State private var query = ""
    @Environment(\.dismiss) private var dismiss
    @Environment(\.horizontalSizeClass) private var sizeClass
    @Environment(\.op) private var c

    init(rows: [ActivityRow], hosts: [ActivityHost], applied: ActivityFilter, isFlagged: @escaping (ActivityRow) -> Bool,
         apply: @escaping (ActivityFilter) -> Void) {
        self.rows = rows
        self.hosts = hosts
        self.applied = applied
        self.isFlagged = isFlagged
        self.apply = apply
        _draft = State(initialValue: applied)
    }

    var body: some View {
        let options = ActivityFilter.options(rows, hosts: hosts, selected: draft)
        let count = draft.apply(rows, isFlagged: isFlagged).count
        let flaggedCount = ActivityFilter(flagged: true).apply(rows, isFlagged: isFlagged).count
        NavigationStack {
            List {
                Section {
                    Button { draft.flagged.toggle() } label: {
                        HStack(spacing: 8) {
                            OPIcon.symbol("flag.fill").view(size: 12).foregroundStyle(c.warning)
                            VStack(alignment: .leading, spacing: 2) {
                                Text("Flagged only").opFont(.footnote).foregroundStyle(c.foreground)
                                Text(flaggedCount == 1 ? "1 session" : "\(flaggedCount) sessions").opFont(.caption).foregroundStyle(c.mutedForeground)
                            }
                            Spacer(minLength: 8)
                            OutlineSwitch(isOn: draft.flagged)
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityRepresentation { Toggle("Flagged only", isOn: $draft.flagged) }
                    .listRowBackground(c.card)
                }
                Section {
                    link(.machines, options.machines)
                    if !options.repositories.isEmpty { link(.repositories, options.repositories) }
                }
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
            .navigationTitle("Filter")
            .navigationBarTitleDisplayMode(.inline)
            .navigationDestination(for: Category.self) { category in
                let all = category == .machines ? options.machines : options.repositories
                List {
                    ForEach(matching(all)) { toggle($0, category.key) }
                }
                .overlay { if matching(all).isEmpty { ContentUnavailableView.search(text: query) } }
                .scrollContentBackground(.hidden)
                .background(c.background)
                .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "Filter \(category.title.lowercased())")
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .navigationTitle(category.title)
                .navigationBarTitleDisplayMode(.inline)
                .onDisappear { query = "" }
                .toolbar {
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Show \(count)") { apply(draft); dismiss() }.disabled(count == 0)
                    }
                }
            }
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Show \(count)") { apply(draft); dismiss() }.disabled(count == 0)
                }
            }
        }
        .presentationDetents(compact ? [.medium, .large] : [.large])
        .presentationSizing(.form)
    }

    private var compact: Bool { sizeClass == .compact }

    private func matching(_ options: [ActivityFilter.Option]) -> [ActivityFilter.Option] {
        let words = query.lowercased().split(whereSeparator: \.isWhitespace)
        return options.filter { o in words.allSatisfy { "\(o.label) \(o.detail ?? "") \(o.id)".lowercased().contains($0) } }
    }

    enum Category: Hashable {
        case machines, repositories

        var title: String { self == .machines ? "Machines" : "GitHub repositories" }
        var key: WritableKeyPath<ActivityFilter, Set<String>> { self == .machines ? \.machines : \.repositories }
    }

    private func link(_ category: Category, _ options: [ActivityFilter.Option]) -> some View {
        NavigationLink(value: category) {
            LabeledContent {
                Text(chosen(draft[keyPath: category.key], options)).opFont(.footnote).foregroundStyle(c.mutedForeground)
            } label: {
                Text(category.title).opFont(.footnote).foregroundStyle(c.foreground)
            }
        }
        .listRowBackground(c.card)
    }

    private func chosen(_ ids: Set<String>, _ options: [ActivityFilter.Option]) -> String {
        switch ids.count {
        case 0: "All"
        case 1: options.first { ids.contains($0.id) }?.label ?? "1 selected"
        default: "\(ids.count) selected"
        }
    }

    private func toggle(_ option: ActivityFilter.Option, _ key: WritableKeyPath<ActivityFilter, Set<String>>) -> some View {
        let on = draft[keyPath: key].contains(option.id)
        return Button {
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
