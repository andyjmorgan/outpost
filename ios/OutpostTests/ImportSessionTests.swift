import OutpostTransport
import OutpostWire
import XCTest
@testable import Outpost

final class ImportSessionTests: XCTestCase {
    private final class Sent: @unchecked Sendable {
        var commands: [Command] = []
        var lists: [SessionsImportableParams] = []
        var fail: Error?
    }

    @MainActor
    private func model(_ sent: Sent, grok: Bool = false, pi: Bool = false, piTool: ToolVersion? = ToolVersion(version: "1.9.1", permissionModes: [.ask]),
                       mode: String = "full-access") -> ImportSessionModel {
        let ask = ToolVersion(version: "1", permissionModes: [.ask])
        let host = HostHelloParams(deviceId: "d", instanceId: "i", startedAt: "", hostname: "h", os: "darwin", arch: "arm64", user: "u",
                                   home: "/Users/u", agentVersion: "v", protocol: 1, capabilities: ["sessions.importable"],
                                   codex: ToolVersion(version: "1"), claude: ToolVersion(version: "1"), antigravity: ask, grok: ask, opencode: ask, pi: piTool)
        let session = ImportableSession(nativeId: "n1", profile: "work", title: "t", cwd: "/Users/u/p", updatedAt: "2026-12-10T10:00:00Z", cwdMissing: false)
        return ImportSessionModel(machine: "h", host: host, grok: grok, pi: pi, backend: .init(
            list: { params in
                sent.lists.append(params)
                return SessionsImportableResult(sessions: [session], live: 1)
            },
            send: { command in
                sent.commands.append(command)
                if let fail = sent.fail { throw fail }
            },
            defaultMode: { mode }), delay: .milliseconds(10))
    }

    @MainActor
    private func waitForList(_ m: ImportSessionModel) async throws {
        for _ in 0..<200 where m.result == nil || m.loading { try await Task.sleep(for: .milliseconds(5)) }
        XCTAssertNotNil(m.result)
    }

    @MainActor
    func testOfferedOnlyWithSwitchSteerAndCapability() {
        XCTAssertTrue(ImportSessionModel.offered(on: true, connected: true, scopes: ["view", "steer"], capabilities: ["sessions.importable"]))
        XCTAssertFalse(ImportSessionModel.offered(on: false, connected: true, scopes: ["steer"], capabilities: ["sessions.importable"]))
        XCTAssertFalse(ImportSessionModel.offered(on: true, connected: true, scopes: ["view"], capabilities: ["sessions.importable"]))
        XCTAssertFalse(ImportSessionModel.offered(on: true, connected: true, scopes: ["steer"], capabilities: []))
        XCTAssertFalse(ImportSessionModel.offered(on: true, connected: false, scopes: ["steer"], capabilities: ["sessions.importable"]))
    }

    @MainActor
    func testModeNeverExceedsWhatTheAgentOffers() {
        XCTAssertEqual(ImportSessionModel.resolve("full-access", harness: .claude, tool: nil), "full-access")
        XCTAssertEqual(ImportSessionModel.resolve("plan", harness: .claude, tool: nil), "ask")
        XCTAssertEqual(ImportSessionModel.resolve("plan", harness: .codex, tool: nil), "ask")
        let askOnly = ToolVersion(version: "1", permissionModes: [.ask])
        XCTAssertEqual(ImportSessionModel.resolve("full-access", harness: .gemini, tool: askOnly), "ask")
    }

    @MainActor
    func testChoicesLeaveOutOpenCodeAndGrokWhenOff() {
        let sent = Sent()
        XCTAssertEqual(model(sent).choices, [.claude, .codex, .gemini])
        XCTAssertEqual(model(sent, grok: true).choices, [.claude, .codex, .gemini, .grok])
    }

    @MainActor
    func testPiNeedsItsSwitchAndACLIItCanDrive() {
        let sent = Sent()
        XCTAssertEqual(model(sent, pi: true).choices, [.claude, .codex, .gemini, .pi])
        XCTAssertEqual(model(sent, grok: true, pi: true).choices, [.claude, .codex, .gemini, .grok, .pi])
        // Too old to drive: listed without modes.
        XCTAssertEqual(model(sent, pi: true, piTool: ToolVersion(version: "1.9.0")).choices, [.claude, .codex, .gemini])
        XCTAssertEqual(model(sent, pi: true, piTool: nil).choices, [.claude, .codex, .gemini])
        let askOnly = ToolVersion(version: "1.9.1", permissionModes: [.ask])
        XCTAssertEqual(ImportSessionModel.resolve("full-access", harness: .pi, tool: askOnly), "ask")
    }

    @MainActor
    func testPiImportSendsItsHarness() async throws {
        let sent = Sent()
        let m = model(sent, pi: true, mode: "ask")
        await m.load()
        m.pick(.pi)
        try await waitForList(m)
        XCTAssertEqual(sent.lists.first?.harness, "pi")
        m.picked = "n1"
        _ = await m.run(fork: false)
        let command = try XCTUnwrap(sent.commands.first)
        guard case .object(let args)? = command.args else { return XCTFail("no args") }
        XCTAssertEqual(args["harness"], .string("pi"))
        XCTAssertNil(args["fork"])
        XCTAssertEqual(args["mode"], .string("ask"))
    }

    @MainActor
    func testImportSendsTheConversationAndResolvedMode() async throws {
        let sent = Sent()
        let m = model(sent, mode: "plan")
        await m.load()
        m.pick(.claude)
        try await waitForList(m)
        XCTAssertEqual(sent.lists.first?.harness, "claude")
        m.picked = "n1"
        let id = await m.run(fork: true)
        let command = try XCTUnwrap(sent.commands.first)
        XCTAssertEqual(command.op, "session.import")
        XCTAssertNil(command.sessionId)
        guard case .object(let args)? = command.args else { return XCTFail("no args") }
        XCTAssertEqual(args["sessionId"], .string(try XCTUnwrap(id)))
        XCTAssertEqual(args["nativeId"], .string("n1"))
        XCTAssertEqual(args["profile"], .string("work"))
        XCTAssertEqual(args["fork"], .bool(true))
        XCTAssertEqual(args["mode"], .string("ask"))
        XCTAssertNil(m.attempt)
    }

    @MainActor
    func testUnansweredImportRetriesUnderTheSameIds() async throws {
        let sent = Sent()
        sent.fail = CallTimedOut(method: "command")
        let m = model(sent)
        await m.load()
        m.pick(.codex)
        try await waitForList(m)
        m.picked = "n1"
        let first = await m.run(fork: false)
        XCTAssertNil(first)
        XCTAssertNotNil(m.error)
        sent.fail = nil
        let second = await m.run(fork: false)
        XCTAssertNotNil(second)
        XCTAssertEqual(sent.commands.count, 2)
        XCTAssertEqual(sent.commands[0].id, sent.commands[1].id)
        XCTAssertEqual(sent.commands[0].args, sent.commands[1].args)
    }

    @MainActor
    func testRefusedImportStartsAfresh() async throws {
        let sent = Sent()
        sent.fail = OutpostTransport.RpcError(code: 409, message: "Open in another process.")
        let m = model(sent)
        await m.load()
        m.pick(.claude)
        try await waitForList(m)
        m.picked = "n1"
        let refused = await m.run(fork: false)
        XCTAssertNil(refused)
        XCTAssertEqual(m.error, "Open in another process.")
        XCTAssertNil(m.attempt)
        _ = await m.run(fork: false)
        XCTAssertNotEqual(sent.commands[0].id, sent.commands[1].id)
    }
}
