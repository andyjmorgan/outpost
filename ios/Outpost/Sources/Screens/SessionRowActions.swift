import OutpostModel
import OutpostTransport
import SwiftUI

@MainActor
struct SessionRowCommands {
    let app: AppModel
    let row: ActivityRow

    var archived: Bool { row.session.archivedAt != nil }

    var canArchive: Bool {
        row.session.agent == nil && !row.stale && !(row.session.preparation != nil && row.session.status == "starting")
    }

    var canManage: Bool { row.session.agent == nil && !row.stale }

    var idle: Bool { row.session.status == "idle" }

    private var favoriteId: String { FavoriteAgents.id(hostId: row.hostId, sessionId: row.session.id) }
    var canFavorite: Bool { row.session.agent != nil }
    var favorite: Bool { app.favorites.contains(favoriteId) }

    func toggleFavorite() {
        guard !app.favorites.toggle(favoriteId) else { return }
        app.toasts.show(OPToast(id: "favorites-full", kind: .error, title: "Three favourites at most. Remove one first."))
    }

    var canStop: Bool {
        !row.stale && row.session.archivedAt == nil && ["running", "starting", "waiting"].contains(row.session.status)
    }

    func archive() { run("archive") { [archived] in try await $0.archive(!archived) } }
    func stop() { run("stop") { try await $0.interrupt() } }
    func delete() { run("delete") { try await $0.delete() } }
    func rename(_ title: String) { run("rename") { try await $0.rename(title) } }

    private func run(_ kind: String, _ command: @escaping @Sendable (SessionCommands) async throws -> Int) {
        let manager = app.transport.manager, hostId = row.hostId, toasts = app.toasts, id = row.id
        let commands = SessionCommands(sessionId: row.session.id) { try await manager.connect(hostId) }
        Task {
            do { _ = try await command(commands) } catch {
                let message = (error as? RpcError)?.message ?? "The machine is not reachable right now."
                toasts.show(OPToast(id: "\(kind)-\(id)", kind: .error, title: message))
            }
        }
    }
}

private struct SessionRowMenu: ViewModifier {
    let commands: SessionRowCommands
    let open: () -> Void
    @Binding var deleting: Bool
    @State private var renaming = false
    @State private var newTitle = ""

    func body(content: Content) -> some View {
        content
            .contextMenu {
                Button("Open", systemImage: "arrow.up.forward.app", action: open)
                if commands.canStop {
                    Button("Stop", systemImage: "stop.circle") { commands.stop() }
                }
                if commands.canFavorite {
                    Button(commands.favorite ? "Remove favourite" : "Favourite",
                           systemImage: commands.favorite ? "star.slash" : "star") { commands.toggleFavorite() }
                }
                if commands.canManage {
                    Section {
                        if commands.canArchive, commands.archived {
                            Button("Reopen", systemImage: "arrow.counterclockwise") { commands.archive() }
                        } else if commands.canArchive, commands.idle {
                            Button("Mark complete", systemImage: "checkmark.circle") { commands.archive() }
                        }
                        Button("Rename", systemImage: "pencil") {
                            newTitle = commands.row.title
                            renaming = true
                        }
                    }
                    Section {
                        Button("Delete", systemImage: "trash", role: .destructive) { deleting = true }
                    }
                }
            }
            .alert("Rename session", isPresented: $renaming) {
                TextField("Session name", text: $newTitle)
                Button("Cancel", role: .cancel) {}
                Button("Rename") {
                    let title = newTitle.trimmingCharacters(in: .whitespacesAndNewlines)
                    if !title.isEmpty { commands.rename(title) }
                }
                .disabled(newTitle.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
            .alert("Delete this session?", isPresented: $deleting) {
                Button("Cancel", role: .cancel) {}
                Button("Delete", role: .destructive) { commands.delete() }
            } message: {
                Text("Its conversation is removed from the machine for good. Files it changed stay as they are.")
            }
    }
}

extension View {
    func sessionRowMenu(_ commands: SessionRowCommands, deleting: Binding<Bool>, open: @escaping () -> Void) -> some View {
        modifier(SessionRowMenu(commands: commands, open: open, deleting: deleting))
    }
}
