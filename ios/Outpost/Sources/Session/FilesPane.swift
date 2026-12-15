import OutpostModel
import OutpostTransport
import SwiftUI

struct FilesSheet: View {
    let start: String
    let home: String?
    let list: (String) async throws -> [FileEntry]
    let read: (String) async -> FileText
    var inline = false
    var stamp = 0
    var title = "Files"
    /// File actions available on this machine.
    var ops = FileOps()
    @State private var file: String?

    var body: some View {
        if inline {
            ZStack {
                FilesBrowser(start: start, home: home, list: list, openFile: { file = $0 }, stamp: stamp, ops: ops)
                    .opacity(file == nil ? 1 : 0)
                    .allowsHitTesting(file == nil)
                    .accessibilityHidden(file != nil)
                if let file {
                    FilePanel(path: file, home: home, read: read, stamp: stamp) { self.file = nil }
                        .id(file)
                }
            }
        } else {
            NavigationStack {
                FilesBrowser(start: start, home: home, list: list, ops: ops)
                    .navigationTitle(title)
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        ToolbarItem(placement: .confirmationAction) {
                            OPCloseButton()
                        }
                    }
                    .navigationDestination(for: FileRef.self) { ref in
                        FileScreen(path: ref.path, home: home, read: read)
                    }
            }
        }
    }
}

struct FileRef: Hashable {
    let path: String
}

typealias CreateFolder = (_ path: String) async throws -> String

/// File actions in the Files browser. Each is nil where it is not offered
/// (FileActionsAllowed). Deleting is permanent: the machine has no trash.
struct FileOps {
    var createFolder: CreateFolder?
    var rename: ((_ path: String, _ name: String) async throws -> Void)?
    var remove: ((_ path: String, _ isDir: Bool) async throws -> Void)?
    /// Folders sessions work in, to warn before removing or renaming one.
    var sessionFolders: [String] = []
}

struct FileTarget: Identifiable {
    let path: String
    let name: String
    let isDir: Bool
    var id: String { path }
}

struct FilesBrowser: View {
    let start: String
    let home: String?
    let list: (String) async throws -> [FileEntry]
    var openFile: ((String) -> Void)?
    var stamp = 0
    var ops = FileOps()
    @State private var renaming: FileTarget?
    @State private var deleting: FileTarget?
    @State private var root = ""
    @State private var field = ""
    @State private var selected = ""
    @State private var hidden = true
    @State private var listings = FolderListings()
    @State private var open: Set<String> = []
    @State private var reveal: String?
    @Environment(\.op) private var c

    var body: some View {
        ScrollViewReader { reader in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    rows(root, depth: 0)
                }
                .padding(.horizontal, 8)
                .padding(.vertical, 8)
            }
            .onChange(of: reveal) { _, path in
                if let path { reader.scrollTo(path); reveal = nil }
            }
        }
        .refreshable { await reload() }
        .safeAreaInset(edge: .top, spacing: 0) { toolbar }
        .background(c.background)
        .onAppear {
            guard root.isEmpty else { return }
            root = start
            field = start
            selected = start
        }
        .task(id: root) { await load(root) }
        .onChange(of: stamp) { _, _ in Task { await reload() } }
        .sheet(item: $renaming) { target in
            FileNameSheet(action: .rename(target),
                          holdsSession: FileActionsAllowed.holdsSession(target.path, folders: ops.sessionFolders)) { name in
                try await ops.rename?(target.path, name)
                await changed(target.path, to: PathText.join(PathText.parent(target.path), name))
            }
        }
        .sheet(item: $deleting) { target in
            FileDeleteSheet(target: target,
                            holdsSession: FileActionsAllowed.holdsSession(target.path, folders: ops.sessionFolders)) {
                try await ops.remove?(target.path, target.isDir)
                await changed(target.path, to: nil)
            }
        }
        .accessibilityLabel("Files under \(root)")
    }

    private var toolbar: some View {
        HStack(spacing: 4) {
            tool(.cornerLeftUp, "Up one folder") { reroot(PathText.parent(root)) }
                .disabled(root.isEmpty || root == PathText.parent(root))
            TextField("", text: $field, prompt: Text("Folder path").foregroundStyle(c.faintForeground))
                .opFont(.mono).foregroundStyle(c.foreground)
                .textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.URL)
                .submitLabel(.go)
                .onSubmit(go)
                .accessibilityLabel("Folder path")
                .padding(.horizontal, 4)
            tool(.home, "Home folder") { reroot(home ?? "/") }
            tool(hidden ? .eye : .eyeOff, "Show hidden entries", on: hidden) { hidden.toggle() }
                .accessibilityAddTraits(.isToggle)
                .accessibilityValue(hidden ? "on" : "off")
            tool(.refreshCw, "Refresh") { Task { await reload() } }
            if let create = ops.createFolder {
                NewFolderButton(parent: field.trimmingCharacters(in: .whitespaces), create: create) { path, dotName in
                    if dotName { hidden = true }
                    let parent = PathText.parent(path)
                    reroot(parent, selecting: path)
                    Task {
                        await load(parent, force: true)
                        if selected == path { reveal = path }
                    }
                }
            }
        }
        .padding(.horizontal, 8).padding(.vertical, 6)
        .background(c.background)
        .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
    }

    private func tool(_ icon: OPIcon, _ label: String, on: Bool = false, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            icon.view(size: OPSize.icon)
                .foregroundStyle(on ? c.foreground : c.mutedForeground)
                .frame(width: OPSize.controlSmall, height: OPSize.controlSmall)
                .background(on ? c.elevated : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
                .opHitTarget()
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
    }

    private func go() {
        let path = field.trimmingCharacters(in: .whitespaces)
        guard PathText.isAbsolute(path) else { field = selected; return }
        selected = path
        if !PathText.contains(root, path) { reroot(path) }
    }

    private func visible(_ entries: [FileEntry]) -> [FileEntry] {
        hidden ? entries : entries.filter { !$0.name.hasPrefix(".") }
    }

    private func rows(_ path: String, depth: Int) -> AnyView {
        AnyView(Group {
            if let error = listings.errors[path] {
                status(SessionScreenModel.describe(error), depth: depth, danger: true)
            } else if let entries = listings.children[path] {
                let shown = visible(entries)
                if shown.isEmpty { status("Empty", depth: depth) }
                ForEach(shown, id: \.path) { entry in
                    row(entry, depth: depth).id(entry.path)
                    if entry.isDir, open.contains(entry.path) { rows(entry.path, depth: depth + 1) }
                }
            } else if listings.isLoading(path) {
                status("Listing…", depth: depth)
            }
        })
    }

    @ViewBuilder private func row(_ entry: FileEntry, depth: Int) -> some View {
        let label = FileTreeRow(entry: entry, depth: depth, open: open.contains(entry.path), selected: selected == entry.path)
        if entry.isDir {
            Button { toggle(entry) } label: { label }
                .buttonStyle(.plain)
                .contextMenu { menu(entry) }
        } else if let openFile {
            Button { selected = entry.path; openFile(entry.path) } label: { label }
                .buttonStyle(.plain)
                .contextMenu { menu(entry) }
        } else {
            NavigationLink(value: FileRef(path: entry.path)) { label }
                .buttonStyle(.plain)
                .contextMenu { menu(entry) }
        }
    }

    @ViewBuilder private func menu(_ entry: FileEntry) -> some View {
        Button("Copy path", systemImage: "doc.on.doc") { UIPasteboard.general.string = entry.path }
        if ops.rename != nil {
            Button("Rename…", systemImage: "pencil") {
                renaming = FileTarget(path: entry.path, name: entry.name, isDir: entry.isDir)
            }
        }
        if ops.remove != nil {
            Button("Delete…", systemImage: "trash", role: .destructive) {
                deleting = FileTarget(path: entry.path, name: entry.name, isDir: entry.isDir)
            }
        }
    }

    /// A path was renamed (to) or removed (nil): read its folder again and forget it was open.
    private func changed(_ path: String, to: String?) async {
        let gone = { (p: String) in p == path || PathText.contains(path, p) }
        open = Set(open.filter { !gone($0) })
        listings.forget(where: gone)
        if gone(selected) { selected = to ?? PathText.parent(path) }
        if gone(root) { reroot(to ?? PathText.parent(path)) }
        await load(PathText.parent(path), force: true)
    }

    private func toggle(_ entry: FileEntry) {
        selected = entry.path
        field = entry.path
        if open.contains(entry.path) {
            open.remove(entry.path)
        } else {
            open.insert(entry.path)
            Task { await load(entry.path) }
        }
    }

    private func status(_ text: String, depth: Int, danger: Bool = false) -> some View {
        Text(text).opFont(.footnote).foregroundStyle(danger ? c.danger : c.faintForeground)
            .padding(.leading, CGFloat(depth) * 16 + 22)
            .frame(minHeight: 28, alignment: .leading)
    }

    private func reroot(_ path: String, selecting child: String? = nil) {
        guard !path.isEmpty else { return }
        root = path
        field = child ?? path
        selected = field
        open = []
    }

    private func reload() async {
        let folders = [root] + open.sorted()
        for path in folders { await load(path, force: true) }
    }

    private func load(_ path: String, force: Bool = false) async {
        await listings.load(path, force: force) { try await list(path) }
    }
}

struct FileTreeRow: View {
    let entry: FileEntry
    let depth: Int
    let open: Bool
    let selected: Bool
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 6) {
            OPIcon.chevronRight.view(size: 9).foregroundStyle(c.faintForeground)
                .rotationEffect(.degrees(open ? 90 : 0))
                .opacity(entry.isDir ? 1 : 0)
            (entry.isDir ? OPIcon.folder : OPIcon.file).view(size: 12)
                .foregroundStyle(entry.isDir ? c.mutedForeground : c.faintForeground)
            Text(entry.name).opFont(.mono).lineLimit(1).truncationMode(.middle)
                .foregroundStyle(c.foreground)
            Spacer(minLength: 0)
        }
        .padding(.leading, CGFloat(depth) * 16 + 4)
        .frame(minHeight: 30)
        .background(selected ? c.accentSubtle : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
        .contentShape(Rectangle())
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(entry.name)
        .accessibilityValue(entry.isDir ? (open ? "folder, expanded" : "folder, collapsed") : "file")
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

struct FileScreen: View {
    let path: String
    let home: String?
    let read: (String) async -> FileText
    @State private var file: FileText?
    @State private var source = false
    @Environment(\.op) private var c

    private var name: String { path.split(separator: "/").last.map(String.init) ?? path }

    var body: some View {
        VStack(spacing: 0) {
            if let note = file?.note {
                Text(note).opFont(.footnote).foregroundStyle(c.mutedForeground)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 16).padding(.vertical, 8)
                    .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
            }
            if let text = file?.text {
                FileContent(path: path, text: text, source: source)
            } else if file == nil {
                Text("Reading…").opFont(.footnote).foregroundStyle(c.mutedForeground)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 16).padding(.vertical, 8)
            }
            Spacer(minLength: 0)
        }
        .background(c.background)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .principal) {
                VStack(spacing: 0) {
                    Text(name).opFont(.bodyStrong).foregroundStyle(c.foreground).lineLimit(1)
                    Text(PathText.tilde(path, home: home)).opFont(.monoSmall).foregroundStyle(c.mutedForeground)
                        .lineLimit(1).truncationMode(.head)
                }
                .frame(maxWidth: 240)
                .accessibilityElement(children: .combine)
            }
            ToolbarItemGroup(placement: .topBarTrailing) {
                if let text = file?.text, FileContent.renders(path: path, text: text) {
                    Button(source ? "Rendered" : "Source") { source.toggle() }
                        .opFont(.footnoteMedium).tint(c.mutedForeground)
                        .accessibilityAddTraits(source ? .isSelected : [])
                }
                if let text = file?.text {
                    ShareLink(item: text, preview: SharePreview(name)) { OPIcon.symbol("square.and.arrow.up").view(size: 14) }
                        .tint(c.mutedForeground)
                        .accessibilityLabel("Share")
                }
            }
        }
        .task { file = await read(path) }
        .refreshable { file = await read(path) }
    }
}

/// A file shown in place of the tree in the side pane, with its own back row instead of a navigation bar.
struct FilePanel: View {
    let path: String
    let home: String?
    let read: (String) async -> FileText
    var stamp = 0
    let back: () -> Void
    @State private var file: FileText?
    @State private var source = false
    @Environment(\.op) private var c

    private var name: String { path.split(separator: "/").last.map(String.init) ?? path }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 4) {
                Button(action: back) {
                    OPIcon.chevronLeft.view(size: OPSize.iconSmall).foregroundStyle(c.mutedForeground)
                        .frame(width: OPSize.controlSmall, height: OPSize.controlSmall)
                        .opHitTarget()
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Back to the files")
                VStack(alignment: .leading, spacing: 0) {
                    Text(name).opFont(.footnoteStrong).foregroundStyle(c.foreground).lineLimit(1)
                    Text(PathText.tilde(path, home: home)).opFont(.monoSmall).foregroundStyle(c.faintForeground)
                        .lineLimit(1).truncationMode(.head)
                }
                .accessibilityElement(children: .combine)
                Spacer(minLength: 4)
                if let text = file?.text, FileContent.renders(path: path, text: text) {
                    Button { source.toggle() } label: {
                        OPIcon.symbol(source ? "doc.richtext" : "chevron.left.forwardslash.chevron.right")
                            .view(size: OPSize.iconSmall).foregroundStyle(c.mutedForeground)
                            .frame(width: OPSize.controlSmall, height: OPSize.controlSmall)
                            .opHitTarget()
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(source ? "Rendered" : "Source")
                }
                if let text = file?.text {
                    ShareLink(item: text, preview: SharePreview(name)) {
                        OPIcon.symbol("square.and.arrow.up").view(size: OPSize.iconSmall)
                            .frame(width: OPSize.controlSmall, height: OPSize.controlSmall)
                    }
                    .tint(c.mutedForeground)
                    .accessibilityLabel("Share")
                }
            }
            .padding(.horizontal, 8).padding(.vertical, 4)
            .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
            if let note = file?.note {
                Text(note).opFont(.footnote).foregroundStyle(c.mutedForeground)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 16).padding(.vertical, 8)
                    .overlay(alignment: .bottom) { Rectangle().fill(c.border).frame(height: 1) }
            }
            if let text = file?.text {
                FileContent(path: path, text: text, source: source)
            } else if file == nil {
                Text("Reading…").opFont(.footnote).foregroundStyle(c.mutedForeground)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 16).padding(.vertical, 8)
            }
            Spacer(minLength: 0)
        }
        .background(c.background)
        .task(id: "\(path)|\(stamp)") {
            let next = await read(path)
            file = next
        }
    }
}

struct FileContent: View {
    let path: String
    let text: String
    let source: Bool
    @Environment(\.op) private var c

    static func json(_ text: String) -> OrderedJSON? {
        if let value = OrderedJSON.parse(text) { return value }
        let lines = text.split(separator: "\n").map(String.init).filter { !$0.trimmingCharacters(in: .whitespaces).isEmpty }
        guard lines.count > 1 else { return nil }
        var values: [OrderedJSON] = []
        for line in lines {
            guard let value = OrderedJSON.parse(line) else { return nil }
            values.append(value)
        }
        return .array(values)
    }

    static func renders(path: String, text: String) -> Bool {
        switch FileShape.of(path) {
        case .markdown: true
        case .json: json(text) != nil
        case .text: false
        }
    }

    var body: some View {
        switch (source, FileShape.of(path)) {
        case (false, .markdown):
            ScrollView {
                MarkdownView(text: text)
                    .frame(maxWidth: OPSize.readable, alignment: .leading)
                    .padding(16)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        case (false, .json):
            if let value = Self.json(text) {
                ScrollView {
                    OPJsonTree(value: value, openDepth: 2).padding(8)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .background(c.code)
            } else {
                plain
            }
        default:
            plain
        }
    }

    private var plain: some View {
        ScrollView([.vertical, .horizontal]) {
            Text(verbatim: text.isEmpty ? "(empty)" : text)
                .opFont(.mono).foregroundStyle(c.codeForeground)
                .fixedSize()
                .textSelection(.enabled)
                .padding(16)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .background(c.code)
    }
}

/// The picker and the Files pane create a child of the folder in the path field.
struct NewFolderButton: View {
    let parent: String
    let create: CreateFolder
    let onCreated: (_ path: String, _ dotName: Bool) -> Void
    @State private var showing = false
    @Environment(\.op) private var c

    var body: some View {
        Button { showing = true } label: {
            Image(systemName: "folder.badge.plus").font(.system(size: OPSize.icon))
                .foregroundStyle(c.mutedForeground).opHitTarget()
        }
        .buttonStyle(.plain)
        .accessibilityLabel("New folder")
        .disabled(!PathText.isAbsolute(parent))
        .sheet(isPresented: $showing) {
            FileNameSheet(action: .newFolder(parent)) { name in
                let path = try await create(PathText.join(parent, name))
                onCreated(path, name.hasPrefix("."))
            }
        }
    }
}

/// Both actions take a single name. The host refuses collisions.
struct FileNameSheet: View {
    enum Action {
        case newFolder(String)
        case rename(FileTarget)
    }

    let action: Action
    var holdsSession = false
    let perform: (String) async throws -> Void
    @State private var name = ""
    @State private var busy = false
    @State private var error: String?
    @FocusState private var focused: Bool
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    private var clean: String { name.trimmingCharacters(in: .whitespaces) }
    private var target: FileTarget? {
        if case .rename(let target) = action { return target }
        return nil
    }
    private var valid: Bool { PathText.isFolderName(clean) && clean != target?.name }
    private var prompt: String { target == nil ? "Folder name" : "New name" }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(target.map { $0.isDir ? "Rename folder" : "Rename file" } ?? "New folder")
                .opFont(.bodyStrong).foregroundStyle(c.foreground)
            if case .newFolder(let parent) = action {
                Text(parent).opFont(.monoSmall).foregroundStyle(c.mutedForeground).lineLimit(1).truncationMode(.head)
            }
            TextField("", text: $name, prompt: Text(prompt).foregroundStyle(c.faintForeground))
                .opFont(.mono).foregroundStyle(c.foreground)
                .textInputAutocapitalization(.never).autocorrectionDisabled()
                .submitLabel(.done).onSubmit(submit)
                .accessibilityLabel(prompt)
                .focused($focused)
                .disabled(busy)
                .onChange(of: name) { error = nil }
                .padding(8)
                .overlay(RoundedRectangle(cornerRadius: OPRadius.sm).strokeBorder(c.border))
            if holdsSession {
                Text("A session works in this folder. Renaming it moves the folder out from under the session.")
                    .opFont(.footnote).foregroundStyle(c.warning).fixedSize(horizontal: false, vertical: true)
            }
            if let error {
                Text(error).opFont(.footnote).foregroundStyle(c.danger).fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel") { dismiss() }.opStyle(.outline, size: .small).keyboardShortcut(.cancelAction).disabled(busy)
                Button(busy ? "Working…" : (target == nil ? "Create" : "Rename"), action: submit)
                    .opStyle(.accentOutline, size: .small)
                    .disabled(busy || !valid)
            }
            .padding(.top, 4)
            Spacer(minLength: 0)
        }
        .padding(16)
        .background(c.background)
        .presentationDetents([.height(holdsSession || error != nil ? 260 : 200)])
        .presentationDragIndicator(.visible)
        .interactiveDismissDisabled(busy)
        .onAppear {
            name = target?.name ?? ""
            if target == nil { focused = true }
        }
    }

    private func submit() {
        guard !busy, valid else { return }
        busy = true
        error = nil
        Task {
            do {
                try await perform(clean)
                dismiss()
            } catch {
                self.error = SessionScreenModel.describe(error)
                focused = true
            }
            busy = false
        }
    }
}

/// Confirms a delete. It is permanent: the machine has no trash.
struct FileDeleteSheet: View {
    let target: FileTarget
    let holdsSession: Bool
    let perform: () async throws -> Void
    @State private var busy = false
    @State private var error: String?
    @Environment(\.dismiss) private var dismiss
    @Environment(\.op) private var c

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("Delete \(target.name)?").opFont(.bodyStrong).foregroundStyle(c.foreground).lineLimit(2)
            Text(target.isDir
                 ? "This deletes the folder and everything in it from the machine for good. There is no trash."
                 : "This deletes the file from the machine for good. There is no trash.")
                .opFont(.footnote).foregroundStyle(c.mutedForeground).fixedSize(horizontal: false, vertical: true)
            if holdsSession {
                Text("A session works in this folder.").opFont(.footnote).foregroundStyle(c.warning)
            }
            if let error {
                Text(error).opFont(.footnote).foregroundStyle(c.danger).fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                Spacer()
                Button("Cancel") { dismiss() }.opStyle(.outline, size: .small).keyboardShortcut(.cancelAction)
                Button(busy ? "Working…" : "Delete") {
                    busy = true
                    error = nil
                    Task {
                        do {
                            try await perform()
                            dismiss()
                        } catch {
                            self.error = SessionScreenModel.describe(error)
                        }
                        busy = false
                    }
                }
                .opStyle(.dangerOutline, size: .small)
                .disabled(busy)
            }
            .padding(.top, 8)
            Spacer(minLength: 0)
        }
        .padding(16)
        .background(c.background)
        .presentationDetents([.height(holdsSession || error != nil ? 220 : 180)])
        .presentationDragIndicator(.visible)
    }
}
