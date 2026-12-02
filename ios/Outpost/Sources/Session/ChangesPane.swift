import OutpostModel
import OutpostTransport
import SwiftUI

struct ChangesSheet: View {
    let panes: SessionPanes
    let cwd: String
    var inline = false
    @Environment(\.op) private var c

    var body: some View {
        if inline {
            list
        } else {
            NavigationStack {
                list
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        ToolbarItem(placement: .principal) {
                            HStack(spacing: 8) {
                                Text("Changes").opFont(.bodyStrong).foregroundStyle(c.foreground)
                                if let git = panes.git {
                                    ChangeSize(files: git.files.count, additions: git.additions, deletions: git.deletions)
                                }
                            }
                            .accessibilityElement(children: .combine)
                        }
                        ToolbarItem(placement: .confirmationAction) {
                            OPCloseButton()
                        }
                    }
            }
            .onAppear { panes.refreshGit(cwd: cwd, after: .zero) }
        }
    }

    private var list: some View {
        Group {
            if let git = panes.git {
                ScrollView {
                    ChangesList(changes: git, stamp: panes.gitStamp, diff: { await panes.diff(cwd: cwd, path: $0) },
                                read: git.root.map { root in { await panes.read(PathText.join(root, $0)) } })
                }
                .refreshable { panes.refreshGit(cwd: cwd, after: .zero) }
            } else {
                Text("Reading…").opFont(.body).foregroundStyle(c.mutedForeground)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .background(c.background)
    }
}

struct ChangeSize: View {
    let files: Int
    let additions: Int
    let deletions: Int
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 4) {
            Text(files == 1 ? "1 file" : "\(files) files").foregroundStyle(c.mutedForeground)
            if additions > 0 || deletions > 0 { ChangeCounts(additions: additions, deletions: deletions) }
        }
        .opFont(.monoSmall)
    }
}

struct ChangeCounts: View {
    let additions: Int
    let deletions: Int
    @Environment(\.op) private var c

    var body: some View {
        (Text("+\(additions)").foregroundStyle(c.success) + Text(" ") + Text("−\(deletions)").foregroundStyle(c.danger))
            .opFont(.monoSmall)
            .accessibilityLabel("\(additions) additions, \(deletions) deletions")
    }
}

struct ChangesList: View {
    let changes: GitChanges
    var stamp = 0
    let diff: (String) async -> String
    var read: ((String) async -> FileText)?
    @Environment(\.op) private var c

    var body: some View {
        if changes.files.isEmpty {
            Text("Nothing has changed since the last commit.").opFont(.body).foregroundStyle(c.mutedForeground)
                .multilineTextAlignment(.center)
                .frame(maxWidth: .infinity).padding(.vertical, 32).padding(.horizontal, 16)
        } else {
            LazyVStack(spacing: 0) {
                ForEach(changes.files) { file in
                    ChangeRow(file: file, stamp: stamp, diff: diff, read: file.kind == .deleted ? nil : read)
                    Rectangle().fill(c.border).frame(height: 1)
                }
            }
        }
    }
}

struct ChangeRow: View {
    let file: ChangedFile
    let stamp: Int
    let diff: (String) async -> String
    let read: ((String) async -> FileText)?
    @State private var open = false
    @State private var showsFile: Bool
    @State private var patch: String?
    @State private var content: FileText?
    @Environment(\.op) private var c

    init(file: ChangedFile, stamp: Int, diff: @escaping (String) async -> String, read: ((String) async -> FileText)?,
         open: Bool = false) {
        self.file = file
        self.stamp = stamp
        self.diff = diff
        self.read = read
        _open = State(initialValue: open)
        _showsFile = State(initialValue: read != nil && file.kind == .untracked)
    }

    private var viewingFile: Bool { read != nil && showsFile }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                Button { open.toggle() } label: { header }
                    .buttonStyle(OPRowButtonStyle())
                if open, read != nil { viewToggle }
            }
            .padding(.trailing, open && read != nil ? 16 : 0)
            if open {
                opened.padding(.horizontal, 16).padding(.bottom, 8)
            }
        }
        .task(id: "\(open)|\(viewingFile)|\(stamp)") {
            guard open else { return }
            if viewingFile, let read {
                content = await read(file.path)
            } else {
                patch = await diff(file.path)
            }
        }
    }

    private var header: some View {
        HStack(spacing: 8) {
            OPIcon.chevronRight.view(size: 10).foregroundStyle(c.faintForeground)
                .rotationEffect(.degrees(open ? 90 : 0))
                .animation(OPMotion.fast, value: open)
            Text(file.kind.letter).opFont(.monoSmall).fontWeight(.semibold).foregroundStyle(tone)
                .frame(width: 12)
            (Text(file.folder).foregroundStyle(c.faintForeground) + Text(file.name).foregroundStyle(c.foreground))
                .opFont(.mono).lineLimit(1).truncationMode(.head)
                .frame(maxWidth: .infinity, alignment: .leading)
            if file.additions > 0 || file.deletions > 0 {
                ChangeCounts(additions: file.additions, deletions: file.deletions)
            }
        }
        .padding(.horizontal, 16).padding(.vertical, 6)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(file.path), \(file.kind.word.lowercased())")
        .accessibilityValue([file.additions > 0 || file.deletions > 0 ? "\(file.additions) additions, \(file.deletions) deletions" : nil,
                             open ? "expanded" : "collapsed"].compactMap { $0 }.joined(separator: ", "))
    }

    private var tone: Color {
        switch file.kind {
        case .added, .untracked: c.success
        case .deleted: c.danger
        case .renamed: c.info
        case .modified: c.warning
        }
    }

    private var viewToggle: some View {
        HStack(spacing: 0) {
            segment("Changes", on: !showsFile) { showsFile = false }
            segment("File", on: showsFile) { showsFile = true }
        }
        .padding(2)
        .opBorder(c.border, radius: OPRadius.md)
    }

    private func segment(_ label: String, on: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(label).opFont(.caption2).fontWeight(.medium)
                .foregroundStyle(on ? c.foreground : c.mutedForeground)
                .padding(.horizontal, 8).padding(.vertical, 2)
                .background(on ? c.elevated : .clear, in: RoundedRectangle(cornerRadius: OPRadius.sm))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? .isSelected : [])
    }

    @ViewBuilder private var opened: some View {
        if viewingFile {
            if let content {
                VStack(alignment: .leading, spacing: 4) {
                    if let text = content.text {
                        FileContent(path: file.path, text: text, source: false)
                            .frame(maxHeight: 420)
                            .clipShape(RoundedRectangle(cornerRadius: OPRadius.sm))
                            .opBorder(c.border, radius: OPRadius.sm)
                    }
                    if let note = content.note { Text(note).opFont(.footnote).foregroundStyle(c.faintForeground) }
                }
            } else {
                reading
            }
        } else if let patch {
            if patch.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                Text(file.kind == .untracked ? "Git does not track this file yet. Its contents are under File."
                     : "Nothing to show as text (a new, empty or binary file).")
                    .opFont(.footnote).foregroundStyle(c.faintForeground)
            } else {
                ScrollView(.vertical) { DiffView(path: nil, diff: patch) }
                    .frame(maxHeight: 320)
                    .fixedSize(horizontal: false, vertical: true)
                    .clipShape(RoundedRectangle(cornerRadius: OPRadius.sm))
                    .contextMenu {
                        Button("Copy diff", systemImage: "doc.on.doc") { UIPasteboard.general.string = patch }
                    }
            }
        } else {
            reading
        }
    }

    private var reading: some View {
        Text("Reading…").opFont(.footnote).foregroundStyle(c.mutedForeground)
    }
}
