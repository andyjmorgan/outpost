import OutpostModel
import OutpostTransport
import SwiftUI

/// One session as a card, for Activity's Cards view from a tablet up. The one exception to "rows, not cards".
struct ActivityCardView: View {
    let row: ActivityRow
    let now: Date
    var flagged = false
    var pinned = false
    var unread = false
    var selected = false
    let open: () -> Void
    @Environment(\.op) private var c

    private var session: Session { row.session }
    private var state: SessionDisplayState { SessionDisplayState(session, stale: row.stale, unread: unread) }
    private var time: String { session.preparation?.reportedAt ?? session.updatedAt }
    private var attention: Bool { state.tone == .warning || state.tone == .danger }

    var body: some View {
        Button(action: open) {
            VStack(alignment: .leading, spacing: 6) {
                head
                HStack(spacing: 8) {
                    OPStatusPill(tone: OutpostTone(state.tone), label: state.label, live: state.live, medium: state.tone == .muted)
                    Spacer(minLength: 0)
                    Text((row.stale ? "Last report " : "") + RelativeTime.short(time, now: now))
                        .opFont(.monoSmall).foregroundStyle(c.mutedForeground).lineLimit(1).fixedSize()
                }
                Spacer(minLength: 0)
                foot
            }
            .padding(.vertical, 12)
            .padding(.leading, 14)
            .padding(.trailing, 12)
            .frame(maxWidth: .infinity, minHeight: 112, maxHeight: 112, alignment: .topLeading)
            .contentShape(RoundedRectangle(cornerRadius: OPRadius.lg))
        }
        .buttonStyle(CardButtonStyle(selected: selected))
    }

    private var head: some View {
        HStack(spacing: 6) {
            OPSessionIcon(harness: Harness(session.harness.rawValue),
                          agent: session.agent.map { (name: row.title, iconURL: URL(string: $0.iconUrl), iconColor: $0.iconColor) },
                          size: .inline, dim: session.status == "idle" && !unread, working: state.live,
                          count: session.archivedAt == nil ? session.backgroundTasks.count : 0)
                .overlay(alignment: .topTrailing) {
                    if attention {
                        Text("!").opFont(.caption2).foregroundStyle(c.background)
                            .frame(width: 11, height: 11)
                            .background(OutpostTone(state.tone).color(c), in: Circle())
                            .offset(x: 4, y: -4)
                    }
                }
            if unread { UnreadSpot() }
            Text(row.title).opFont(unread ? .bodyStrong : .bodyMedium).foregroundStyle(c.foreground).lineLimit(1)
            if pinned { OPIcon.symbol("pin").view(size: 10).rotationEffect(.degrees(45)).foregroundStyle(c.faintForeground) }
            reminder
            Spacer(minLength: 0)
            if flagged { OPIcon.symbol("flag.fill").view(size: 10).foregroundStyle(c.warning) }
        }
    }

    @ViewBuilder private var reminder: some View {
        if let reminder = session.reminder {
            if reminder.firedAt != nil {
                HStack(spacing: 3) {
                    OPIcon.symbol("bell.badge").view(size: 10)
                    Text("Reminder").opFont(.caption2)
                }
                .foregroundStyle(c.foreground).fixedSize()
            } else {
                HStack(spacing: 3) {
                    OPIcon.symbol("alarm").view(size: 10)
                    if let at = Schedules.instant(reminder.at) { Text(Reminders.label(at, now: now)).opFont(.monoSmall) }
                }
                .foregroundStyle(c.faintForeground).fixedSize()
            }
        }
    }

    private var foot: some View {
        let repos = session.repositories ?? []
        let pulls = session.pullRequests ?? []
        let machine = row.stale ? "Reconnecting…" : row.machine
        return HStack(spacing: 6) {
            if !machine.isEmpty { Text(machine).lineLimit(1).layoutPriority(-2) }
            if !machine.isEmpty, !repos.isEmpty || !pulls.isEmpty { Text("·") }
            if let repo = repos.first { SessionRepositoryChip(repository: repo, compact: true).layoutPriority(-1) }
            more(repos.count - 1)
            if let pull = pulls.last { SessionPullRequestChip(pull: pull, compact: true).fixedSize() }
            more(pulls.count - 1)
        }
        .opFont(.footnote).foregroundStyle(c.mutedForeground)
        .frame(maxWidth: .infinity, alignment: .leading)
        .clipped()
    }

    @ViewBuilder private func more(_ n: Int) -> some View {
        if n > 0 { Text("+\(n)").opFont(.monoSmall).foregroundStyle(c.faintForeground).fixedSize() }
    }
}

private struct CardButtonStyle: ButtonStyle {
    let selected: Bool
    @Environment(\.op) private var c
    @State private var hovering = false

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .background(configuration.isPressed || hovering || selected ? c.elevated : c.card, in: RoundedRectangle(cornerRadius: OPRadius.lg))
            .overlay(RoundedRectangle(cornerRadius: OPRadius.lg).strokeBorder(c.border, lineWidth: 1))
            .onHover { hovering = $0 }
    }
}

/// As many cards across as fit at 280 pt or more, 12 pt apart.
struct ActivityCards<Content: View>: View {
    @ViewBuilder let content: Content

    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 280), spacing: 12)], spacing: 12) { content }
    }
}

/// A card with the row's menu on a long press.
struct ActivityCard: View {
    let app: AppModel
    let row: ActivityRow
    let now: Date
    var flagged = false
    var pinned = false
    var unread = false
    var selected = false
    let open: () -> Void
    @State private var deleting = false

    var body: some View {
        ActivityCardView(row: row, now: now, flagged: flagged, pinned: pinned, unread: unread, selected: selected, open: open)
            .sessionRowMenu(SessionRowCommands(app: app, row: row), deleting: $deleting, open: open)
    }
}
