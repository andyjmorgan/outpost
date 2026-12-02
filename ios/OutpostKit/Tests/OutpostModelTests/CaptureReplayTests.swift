import Foundation
import Testing
@testable import OutpostModel
@testable import OutpostTransport

/// Replays captured traffic through SessionView: a snapshot plus the live events that followed must
/// reach the state the host reported in a later, fresh snapshot of the same session.
@MainActor
struct CaptureReplayTests {
    struct Entry: Decodable {
        let dir: String
        let method: String?
        let params: JSONValue?
        let result: JSONValue?
    }

    static func capture(_ name: String) throws -> [Entry] {
        struct File: Decodable { let log: [Entry] }
        let url = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
            .appending(path: "../OutpostWireTests/Fixtures/\(name)").standardizedFileURL
        return try JSONDecoder().decode(File.self, from: Data(contentsOf: url)).log
    }

    static func subscribes(_ log: [Entry], session: String) throws -> [(index: Int, result: SessionSubscribeResult)] {
        try log.enumerated().compactMap { index, entry in
            guard entry.dir == "call", entry.method == "session.subscribe",
                  entry.params?["sessionId"]?.stringValue == session, let result = entry.result else { return nil }
            return (index, try result.decode(SessionSubscribeResult.self))
        }
    }

    @Test(arguments: [
        ("outpost-contract-capture-1.json", "ses_c2c57462-14fa-4fd1-9301-819599931ce5"),
        ("outpost-contract-capture-1.json", "ses_3a89fbc8-1dbd-4ef9-926e-0012912777e6"),
    ])
    func liveEventsReachTheLaterSnapshot(_ file: String, _ sessionId: String) async throws {
        let log = try Self.capture(file)
        let snapshots = try Self.subscribes(log, session: sessionId).filter { $0.result.snapshot != nil }
        try #require(snapshots.count >= 2)
        let (startIndex, start) = snapshots[0]
        let target = try #require(snapshots[1].result.snapshot)

        let batches = try log[startIndex...].compactMap { entry -> SessionEventsParams? in
            guard entry.dir == "notify", entry.method == "session.events", let params = entry.params,
                  params["sub"]?.stringValue == start.sub else { return nil }
            var batch = try params.decode(SessionEventsParams.self)
            batch.events = batch.events.filter { $0.seq <= target.seq }
            return batch
        }
        #expect(!batches.isEmpty)

        let source = FakeSource { _ in start }
        let view = SessionView(sessionId: sessionId)
        await view.attach(source)
        for batch in batches { source.send(batch.sub, batch.events) }
        await until({ view.seq == target.seq }, "replay stopped at seq \(view.seq), expected \(target.seq)")

        #expect(view.state.session == target.session)
        #expect(view.state.items.map(\.id) == target.items.sorted { $0.ordinal < $1.ordinal }.map(\.id))
        #expect(view.state.items == target.items.sorted { $0.ordinal < $1.ordinal })
        #expect(view.state.turns == Dictionary(uniqueKeysWithValues: target.turns.map { ($0.id, $0) }))
        #expect(view.state.requests == Dictionary(uniqueKeysWithValues: target.requests.map { ($0.id, $0) }))
        #expect(view.state.hasMore == target.hasMore)
    }

    @Test func aReplayAnswerAppliesItsEvents() async throws {
        let log = try Self.capture("outpost-contract-capture-1.json")
        let replay = try #require(try Self.subscribes(log, session: "ses_c2c57462-14fa-4fd1-9301-819599931ce5")
            .first { $0.result.mode == .replay })
        let events = replay.result.events ?? []
        let view = SessionView(sessionId: "ses_c2c57462-14fa-4fd1-9301-819599931ce5")
        await view.attach(FakeSource { _ in replay.result })
        #expect(view.state.phase == .live)
        #expect(view.seq == (events.map(\.seq).max() ?? 0))
    }
}
