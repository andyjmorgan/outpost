import OutpostModel
import OutpostTransport
import OutpostWire
import XCTest
@testable import Outpost

final class AgentCompactTests: XCTestCase {
    private final class Sent: @unchecked Sendable {
        var schedules: [AgentsSetScheduleParams] = []
    }

    private func backend(_ sent: Sent) -> AgentsBackend {
        AgentsBackend(
            readDefinition: { _, _ in throw CallTimedOut(method: "x") },
            readSchedule: { _, _ in throw CallTimedOut(method: "x") },
            saveProfile: { _, _, _, _, _ in nil },
            setSchedule: { _, params in
                sent.schedules.append(params)
                return AgentScheduleState(schedule: params.schedule, revision: "s2", wakes: [])
            },
            cancelWake: { _, _, _ in },
            delete: { _, _ in },
            models: { _, _ in [] },
            listFolder: { host, path, _ in
                [FileEntry(name: host, path: PathText.join(path, host), isDir: true, isSymlink: false, size: 0, mtime: "")]
            },
            recentFolders: { host in ["/" + host] },
            createFolder: { host, path in host + ":" + path })
    }

    @MainActor
    func testSwitchingMachinesClearsAgentFolderAndUsesNewHost() async throws {
        let machines = [AgentMachine(id: "one", name: "Laptop", agentHome: "/Users/alex"),
                        AgentMachine(id: "two", name: "Builder", agentHome: "/home/build", canCreateFolder: true)]
        let model = AgentEditorModel(creating: machines, mode: "ask", defaultModels: [:], backend: backend(Sent()))
        model.draft.cwd = "/Users/alex/work"
        await model.loadRecentFolders()
        XCTAssertEqual(model.recentFolders, ["/one"])
        XCTAssertNil(model.createFolder)
        model.setMachine("two")
        XCTAssertNil(model.draft.cwd)
        XCTAssertTrue(model.recentFolders.isEmpty)
        XCTAssertEqual(model.agentHome, "/home/build")
        await model.loadRecentFolders()
        XCTAssertEqual(model.recentFolders, ["/two"])
        let entries = try await model.listFolder("/home/build", hidden: false)
        XCTAssertEqual(entries.first?.path, "/home/build/two")
        let created = try await model.createFolder?("/home/build/project")
        XCTAssertEqual(created, "two:/home/build/project")
    }

    @MainActor
    private func editor(_ sent: Sent, compact: Bool, paused: Bool = false) -> AgentEditorModel {
        let item = AgentListItem(hostId: "h", sessionId: "a", name: "Navi", job: "", machine: "Mac", harness: "claude",
                                 status: "Idle", tone: .muted, manageProfile: false)
        let spec = AgentScheduleSpec(kind: "daily", time: "09:00", zone: "Europe/Dublin", paused: paused ? true : nil, compactAfter: compact ? true : nil)
        return AgentEditorModel(editing: item, profile: nil, revision: nil, schedule: AgentScheduleState(schedule: spec, revision: "s1", wakes: []),
                                offerCompact: true, backend: backend(sent))
    }

    @MainActor
    func testTurningCompactOnSendsIt() async {
        let sent = Sent()
        let m = editor(sent, compact: false, paused: true)
        m.timing.compactAfter = true
        XCTAssertTrue(m.dirty)
        let outcome = await m.save()
        XCTAssertEqual(outcome, .closed)
        XCTAssertEqual(sent.schedules.first?.schedule?.compactAfter, true)
        XCTAssertEqual(sent.schedules.first?.schedule?.paused, true)
    }

    @MainActor
    func testTurningCompactOffDropsIt() async {
        let sent = Sent()
        let m = editor(sent, compact: true)
        m.timing.compactAfter = false
        _ = await m.save()
        XCTAssertNil(sent.schedules.first?.schedule?.compactAfter)
    }

    @MainActor
    func testOtherEditsKeepCompact() async {
        let sent = Sent()
        let m = editor(sent, compact: true)
        XCTAssertFalse(m.dirty)
        m.timing.task = "Report"
        _ = await m.save()
        XCTAssertEqual(sent.schedules.first?.schedule?.compactAfter, true)
    }
}
