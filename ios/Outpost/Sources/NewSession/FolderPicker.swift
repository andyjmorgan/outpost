import OutpostModel
import OutpostWire
import SwiftUI

/// "Choose a folder": a lazy tree of the machine's folders, rooted where the path field says.
struct FolderPicker: View {
    let folder: String
    let home: String?
    let recents: [String]
    var connected = true
    let list: @MainActor (String, Bool) async throws -> [FileEntry]
    var createFolder: CreateFolder?
    let onChoose: (String) -> Void
    @Environment(\.op) private var c
    @State private var root = ""
    @State private var field = ""
    @State private var selected = ""
    @State private var hidden = true
    @State private var listings = FolderListings()
    @State private var open: Set<String> = []
    @State private var reveal: String?

    var body: some View {
        ScrollViewReader { reader in
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    if !recents.isEmpty { recentChips.padding(.bottom, 8) }
                    rowsFor(root, depth: 0)
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 8)
            }
            .onChange(of: reveal) { _, path in
                if let path { reader.scrollTo(path); reveal = nil }
            }
        }
        .refreshable { await reload() }
        .safeAreaInset(edge: .top, spacing: 0) { pathBar }
        .background(c.background)
        .navigationTitle("Choose a folder")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button { onChoose(chosen) } label: { OPIcon.check.view(size: 15).foregroundStyle(PathText.isAbsolute(chosen) ? c.accent : c.faintForeground) }
                    .disabled(!PathText.isAbsolute(chosen))
                    .keyboardShortcut(.return, modifiers: .command)
                    .accessibilityLabel("Use this folder")
            }
        }
        .onAppear {
            guard root.isEmpty else { return }
            let start = PathText.isAbsolute(folder) ? folder : (home ?? "/")
            root = start
            field = start
            selected = start
        }
        .task(id: "\(root)\(hidden)") { await load(root) }
        .onChange(of: connected) { _, connected in if !connected { onChoose(folder) } }
    }

    private var pathBar: some View {
        HStack(spacing: 12) {
            Button { reroot(PathText.parent(root)) } label: { Image(systemName: "arrow.turn.left.up") }
                .disabled(root.isEmpty || root == PathText.parent(root))
                .accessibilityLabel("Up one folder")
            TextField("", text: $field, prompt: Text("Folder path").foregroundStyle(c.faintForeground))
                .opFont(.monoSmall).foregroundStyle(c.foreground)
                .textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.URL)
                .submitLabel(.go)
                .onSubmit {
                    let path = field.trimmingCharacters(in: .whitespaces)
                    guard !path.isEmpty else { field = selected; return }
                    selected = path
                    if PathText.isAbsolute(path), !PathText.contains(root, path) { reroot(path) }
                }
                .accessibilityLabel("Folder path")
            Button { if let home { reroot(home) } } label: { Image(systemName: "house") }
                .accessibilityLabel("Home folder")
            Button { hidden.toggle(); listings = FolderListings() } label: { Image(systemName: hidden ? "eye" : "eye.slash") }
                .accessibilityLabel(hidden ? "Hide hidden entries" : "Show hidden entries")
            if let create = createFolder {
                NewFolderButton(parent: chosen, create: create) { path, dotName in
                    if dotName && !hidden { hidden = true; listings = FolderListings() }
                    let parent = PathText.parent(path)
                    reroot(parent, selecting: path)
                    Task {
                        await load(parent, force: true)
                        if selected == path { reveal = path }
                    }
                }
            }
        }
        .font(.system(size: 13))
        .foregroundStyle(c.mutedForeground)
        .buttonStyle(.plain)
        .padding(.horizontal, 16).padding(.vertical, 8)
        .background(c.background)
        .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
    }

    private var recentChips: some View {
        ScrollView(.horizontal) {
            HStack(spacing: 6) {
                ForEach(recents, id: \.self) { path in
                    Button { selected = path; field = path; reroot(path) } label: {
                        Text(PathText.tilde(path, home: home)).opFont(.monoSmall).lineLimit(1)
                            .foregroundStyle(selected == path ? c.foreground : c.mutedForeground)
                            .padding(.horizontal, 8).padding(.vertical, 4)
                            .background(selected == path ? c.elevated : .clear, in: Capsule())
                            .overlay(Capsule().strokeBorder(selected == path ? c.borderStrong : c.border, lineWidth: 1))
                    }
                    .buttonStyle(.plain)
                }
            }
        }
        .scrollIndicators(.hidden)
    }

    private func rowsFor(_ path: String, depth: Int) -> AnyView {
        AnyView(VStack(alignment: .leading, spacing: 0) {
            if let error = listings.errors[path] {
                status(SessionScreenModel.describe(error), depth: depth, danger: true)
            } else if let entries = listings.children[path] {
                if entries.isEmpty {
                    status(hidden ? "Empty" : "Nothing here (hidden entries are off)", depth: depth)
                }
                ForEach(entries, id: \.path) { entry in
                    row(entry, depth: depth).id(entry.path)
                    if entry.isDir, open.contains(entry.path) { rowsFor(entry.path, depth: depth + 1) }
                }
            } else if listings.isLoading(path) {
                HStack(spacing: 6) {
                    ProgressView().controlSize(.mini)
                    Text("Listing…").opFont(.footnote).foregroundStyle(c.mutedForeground)
                }
                .padding(.leading, CGFloat(depth) * 14).frame(minHeight: 32)
            }
        })
    }

    private func row(_ entry: FileEntry, depth: Int) -> some View {
        let isOpen = open.contains(entry.path)
        let isSelected = selected == entry.path
        return Button {
            guard entry.isDir else { return }
            selected = entry.path
            field = entry.path
            if isOpen { open.remove(entry.path) } else {
                open.insert(entry.path)
                Task { await load(entry.path) }
            }
        } label: {
            HStack(spacing: 6) {
                Image(systemName: "chevron.right").font(.system(size: 9, weight: .semibold))
                    .rotationEffect(.degrees(isOpen ? 90 : 0))
                    .opacity(entry.isDir ? 1 : 0)
                    .foregroundStyle(c.faintForeground)
                Image(systemName: entry.isDir ? (isOpen ? "folder.fill" : "folder") : "doc")
                    .font(.system(size: 12))
                    .foregroundStyle(entry.isDir ? c.mutedForeground : c.faintForeground)
                Text(entry.name).opFont(.footnote).lineLimit(1).truncationMode(.middle)
                    .foregroundStyle(entry.isDir ? c.foreground : c.faintForeground)
                Spacer(minLength: 0)
            }
            .padding(.leading, CGFloat(depth) * 14 + 4)
            .frame(minHeight: 36)
            .background(isSelected ? c.accentSubtle : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .allowsHitTesting(entry.isDir)
        .contextMenu {
            if entry.isDir {
                Button("Use this folder") { onChoose(entry.path) }
                Button("Copy path") { UIPasteboard.general.string = entry.path }
            }
        }
        .accessibilityLabel(entry.name)
        .accessibilityValue(entry.isDir ? (isOpen ? "folder, expanded" : "folder, collapsed") : "file")
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }

    private func status(_ text: String, depth: Int, danger: Bool = false) -> some View {
        HStack(spacing: 6) {
            if danger { Image(systemName: "exclamationmark.triangle").font(.system(size: 11)) }
            Text(text).opFont(.footnote)
        }
        .foregroundStyle(danger ? c.danger : c.mutedForeground)
        .padding(.leading, CGFloat(depth) * 14 + 4)
        .frame(minHeight: 32)
    }

    /// The path field wins when it holds a path that hasn't been submitted yet.
    private var chosen: String {
        let typed = field.trimmingCharacters(in: .whitespaces)
        return typed.isEmpty ? selected : typed
    }

    private func reroot(_ path: String, selecting child: String? = nil) {
        guard !path.isEmpty else { return }
        root = path
        field = child ?? path
        selected = field
        open = []
    }

    private func reload() async {
        listings = FolderListings()
        await load(root)
        for path in open { await load(path) }
    }

    private func load(_ path: String, force: Bool = false) async {
        await listings.load(path, force: force) { try await list(path, hidden) }
    }
}
