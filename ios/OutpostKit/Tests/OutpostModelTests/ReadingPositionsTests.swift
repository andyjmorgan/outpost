import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostWire

@MainActor
struct ReadingPositionsTests {
    func item(_ id: String, _ ordinal: Int, text: String = "hi", status: String = "completed", streaming: Bool = false) -> SessionItem {
        SessionItem(id: id, sessionId: "s", turnId: "t", ordinal: ordinal, type: "assistant_message", status: ItemStatus(rawValue: status),
                    startedAt: "x", body: .object(["text": .string(text), "streaming": .bool(streaming)]))
    }

    @Test func theSeenBoundaryNeverMovesBack() {
        let far = Reading.seen(item("b", 5), footInView: true)
        let near = Reading.seen(item("a", 2), footInView: true)
        #expect(Reading.farther(far, near) == far)
        #expect(Reading.farther(near, far) == far)
        #expect(Reading.farther(far, nil) == far)
    }

    @Test func aReplyThatGrewWhileAwayIsUnseenFromItsStart() {
        let seen = Reading.seen(item("a", 3, text: "half"), footInView: true)
        #expect(Reading.unseenOrdinal([item("a", 3, text: "half")], seen: seen) == 3.5)
        #expect(Reading.unseenOrdinal([item("a", 3, text: "half and more")], seen: seen) == 3)
        #expect(Reading.unseenOrdinal([], seen: seen) == 3.5)
        #expect(Reading.unseenOrdinal([], seen: nil) == nil)
    }

    @Test func aReplyStillStreamingOrCutOffIsNotReadThrough() {
        #expect(!Reading.seen(item("a", 1, streaming: true), footInView: true).complete)
        #expect(!Reading.seen(item("a", 1, status: "running"), footInView: true).complete)
        #expect(!Reading.seen(item("a", 1), footInView: false).complete)
    }

    @Test func positionsAreKeptPerAccountMachineAndSession() {
        let defaults = UserDefaults(suiteName: UUID().uuidString)!
        let store = ReadingPositions(defaults: defaults)
        let key = ReadingPositions.key(account: "u", host: "h", session: "s")
        let other = ReadingPositions.key(account: "v", host: "h", session: "s")
        store.save(ReadingPosition(anchor: .init(id: "a", ordinal: 1), seen: Reading.seen(item("b", 4), footInView: true), following: false), for: key)
        store.save(ReadingPosition(anchor: .init(id: "a", ordinal: 1), seen: Reading.seen(item("a", 1), footInView: true), following: false), for: key)
        let reread = ReadingPositions(defaults: defaults)
        #expect(reread[key]?.seen?.id == "b")
        #expect(reread[other] == nil)
    }
}
