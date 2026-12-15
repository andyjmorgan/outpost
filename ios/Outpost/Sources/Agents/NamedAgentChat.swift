import OutpostModel
import OutpostTransport
import SwiftUI

/// A named chat's title: the avatar, the name, and `<job> · <machine>` under it.
struct NamedAgentTitle: View {
    let name: String
    let job: String
    let machine: String
    var iconUrl = ""
    var iconColor: String?
    var harness = "claude"
    var working = false
    var centred = false
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 8) {
            OPSessionIcon(harness: Harness(harness), agent: (name, URL(string: iconUrl.trimmingCharacters(in: .whitespaces)), iconColor),
                          size: .inline, working: working)
            VStack(alignment: centred ? .center : .leading, spacing: 0) {
                Text(name).opFont(.bodyStrong).foregroundStyle(c.foreground)
                let subtitle = [job, machine].filter { !$0.isEmpty }.joined(separator: " · ")
                if !subtitle.isEmpty {
                    Text(subtitle).opFont(.caption).foregroundStyle(c.mutedForeground)
                }
            }
            .lineLimit(1)
        }
        .accessibilityElement(children: .combine)
    }
}

/// Edit agent from inside its chat: the list's read-then-present flow, and back to Agents once it is deleted.
struct NamedAgentEditing: ViewModifier {
    let app: AppModel
    let item: AgentListItem?
    let session: Session?
    @Binding var trigger: Bool
    var onDeleted: () -> Void
    @State private var model: AgentsModel?

    func body(content: Content) -> some View {
        content
            .onChange(of: trigger) { _, asked in
                guard asked else { return }
                trigger = false
                guard let item, let session else { return }
                let model = model ?? AgentsModel(backend: .live(app.transport.manager))
                self.model = model
                Task {
                    if let refusal = await model.edit(item, session: session) {
                        app.toasts.show(OPToast(id: "agents-error", kind: .error, title: refusal))
                        UINotificationFeedbackGenerator().notificationOccurred(.error)
                    }
                }
            }
            .sheet(item: Binding(get: { model?.editor }, set: { model?.editor = $0 })) { editor in
                AgentEditorSheet(model: editor, onDeleted: onDeleted, onCreated: { _, _ in })
            }
    }
}

extension AgentListItem {
    /// The chat's own agent, with what this device may do to it.
    @MainActor init?(app: AppModel, hostId: String, session: Session?) {
        guard let session, session.agent != nil,
              let row = app.activity.rows.first(where: { $0.hostId == hostId && $0.session.id == session.id }) else { return nil }
        self.init(row: row, host: app.activity.hosts.first { $0.hostId == hostId }, favorite: app.favorites.contains(row), migration: app.agentMigrationOn)
    }
}
