import OutpostModel
import OutpostTransport
import SwiftUI

/// Remembers where the person was in one conversation and where they had read to, and decides where to reopen it.
@MainActor @Observable
final class ConversationReading {
    let initial: ReadingPosition?
    /// The block the "Last seen" line sits before, fixed for this visit.
    private(set) var lastSeenBefore: String?
    private(set) var restoring: Bool
    @ObservationIgnored private let key: String
    @ObservationIgnored private let store: ReadingPositions
    @ObservationIgnored private var blocks: [ConversationBlock] = []
    @ObservationIgnored private var shown: Set<String> = []
    @ObservationIgnored private var whole: Set<String> = []
    @ObservationIgnored private var seen: ReadingPosition.Seen?
    @ObservationIgnored private var pages = 0
    @ObservationIgnored private var recording: Task<Void, Never>?
    @ObservationIgnored var active = true
    @ObservationIgnored var following = true

    init(account: String, hostId: String, sessionId: String, store: ReadingPositions = .shared) {
        key = ReadingPositions.key(account: account, host: hostId, session: sessionId)
        self.store = store
        initial = store[key]
        seen = initial?.seen
        restoring = initial != nil
    }

    enum Restore {
        case wait
        case older
        case end
        case block(String)
    }

    /// Once the conversation is live: the end when nothing is new, else the remembered block, paging back to reach it.
    func restore(items: [SessionItem], blocks: [ConversationBlock], hasMore: Bool, loadingOlder: Bool) -> Restore {
        self.blocks = blocks
        guard restoring, let initial else { return .wait }
        if loadingOlder { return .wait }
        let anchored = blocks.first { $0.items.contains { $0.id == initial.anchor.id } }
        if anchored == nil, hasMore, pages < 8, let first = items.first, first.ordinal > initial.anchor.ordinal {
            pages += 1
            return .older
        }
        restoring = false
        let unseen = Reading.unseenOrdinal(items, seen: initial.seen)
        let last = Double(items.last?.ordinal ?? -1)
        if let unseen, unseen <= last {
            lastSeenBefore = blocks.first { Double($0.items.last?.ordinal ?? -1) >= unseen }?.id
        }
        if initial.following, unseen.map({ $0 > last }) ?? true { return .end }
        let block = anchored ?? blocks.first { ($0.items.first?.ordinal ?? -1) >= initial.anchor.ordinal } ?? blocks.last
        return block.map { .block($0.id) } ?? .end
    }

    func update(_ blocks: [ConversationBlock]) {
        self.blocks = blocks
    }

    func visible(_ id: String, _ on: Bool) {
        if on { shown.insert(id) } else { shown.remove(id) }
        schedule()
    }

    func whole(_ id: String, _ on: Bool) {
        if on { whole.insert(id) } else { whole.remove(id) }
        schedule()
    }

    /// Gives what is on screen a moment there; a streaming update doesn't restart the wait.
    func schedule() {
        guard recording == nil, !restoring, active else { return }
        recording = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(250))
            guard let self, !Task.isCancelled else { return }
            self.recording = nil
            self.record()
        }
    }

    func record() {
        guard !restoring, active else { return }
        let onScreen = blocks.filter { shown.contains($0.id) }
        guard let top = onScreen.first?.items.first else { return }
        for block in onScreen {
            guard let last = block.items.last else { continue }
            seen = Reading.farther(seen, Reading.seen(last, footInView: whole.contains(block.id)))
        }
        store.save(ReadingPosition(anchor: .init(id: top.id, ordinal: top.ordinal), seen: seen, following: following), for: key)
    }

    func stop() {
        recording?.cancel()
        recording = nil
        record()
    }
}

/// The boundary from the previous visit: a centred caption between two hairlines.
struct LastSeenLine: View {
    @Environment(\.op) private var c

    var body: some View {
        HStack(spacing: 12) {
            Rectangle().fill(c.border).frame(height: 1)
            Text("Last seen").opFont(.caption).foregroundStyle(c.mutedForeground).fixedSize()
            Rectangle().fill(c.border).frame(height: 1)
        }
        .padding(.vertical, 12)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Last seen")
    }
}
