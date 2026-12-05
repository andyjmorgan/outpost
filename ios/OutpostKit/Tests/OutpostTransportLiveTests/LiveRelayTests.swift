import CryptoKit
import Foundation
import Testing
@testable import OutpostTransport

/// Runs against a dev relay and host agent (handover §6). Set OUTPOST_DEV_RELAY, e.g. http://127.0.0.1:18080.
let relayURL = ProcessInfo.processInfo.environment["OUTPOST_DEV_RELAY"].flatMap(URL.init(string:))

@Suite(.enabled(if: relayURL != nil, "set OUTPOST_DEV_RELAY to a dev relay"), .serialized)
struct LiveRelayTests {
    let server = relayURL!
    let api = RelayAPI(server: relayURL!, accessToken: { "dev" })

    private func machine() async throws -> RelayHost {
        let host = try await api.hosts().first { $0.dialableKey != nil }
        return try #require(host, "no online machine on the dev relay")
    }

    private func open(_ identity: Identity, _ pattern: NoisePattern, key: Data? = nil, host: RelayHost) async throws -> HostChannel {
        try await HostChannel.open(server: server, hostId: host.hostId, hostKey: key ?? host.dialableKey!,
                                   identity: identity, pattern: pattern, ticket: try await api.ticket())
    }

    private func trusted() async throws -> (Identity, RelayHost) {
        let identity = Identity()
        let host = try await machine()
        let channel = try await open(identity, .ik, host: host)
        _ = try await channel.call("auth.token", .object(["idToken": .string(identity.keyNonce)]))
        await channel.close()
        return (identity, host)
    }

    @Test func configIsDev() async throws {
        #expect(try await RelayAPI.config(server: server).dev)
    }

    @Test func kkFromAnUnknownClientIsUnknownClient() async throws {
        await #expect(throws: ChannelClosed(.known(.unknownClient))) {
            try await open(Identity(), .kk, host: try await machine())
        }
    }

    @Test func anUntrustedCallIsApprovalRequired() async throws {
        let channel = try await open(Identity(), .ik, host: try await machine())
        await #expect(throws: ChannelClosed(.known(.approvalRequired))) { try await channel.call("host.info") }
    }

    @Test func aWrongTokenIsRefused() async throws {
        let channel = try await open(Identity(), .ik, host: try await machine())
        do {
            _ = try await channel.call("auth.token", .object(["idToken": .string("wrong")]))
            Issue.record("auth.token accepted a wrong token")
        } catch let error as RpcError {
            #expect(error.code == 403)
        } catch let closed as ChannelClosed {
            // The relay can drop the 403 and deliver only the Close frame.
            #expect(closed.reason == .known(.notTrusted))
        }
        #expect(await channel.waitForClose() == .known(.notTrusted))
    }

    @Test func firstTrustThenGenericErrors() async throws {
        let identity = Identity()
        let channel = try await open(identity, .ik, host: try await machine())
        let auth = try await channel.call("auth.token", .object(["idToken": .string(identity.keyNonce)]))
        #expect(auth["clientId"] == .string(identity.clientId))
        #expect(auth["scopes"] == .array(["view", "steer", "files", "terminal", "admin"].map(JSONValue.string)))
        let info = try await channel.call("host.info")
        #expect(info["host"]?["hostname"] != nil)
        await #expect(throws: RpcError(code: -32601, message: "method not found: nope.method", data: nil)) {
            try await channel.call("nope.method")
        }
        await #expect(throws: RpcError(code: -32601, message: "host.update is not implemented by this agent version", data: nil)) {
            try await channel.call("host.update")
        }
        do {
            _ = try await channel.call("files.list", .object(["path": .number(5)]))
            Issue.record("files.list accepted a number path")
        } catch let error as RpcError {
            #expect(error.code == 422)
            #expect(error.message.hasPrefix("invalid params for files.list"))
        }
        await channel.close()
    }

    @Test func kkReconnectCarriesA120kBMessage() async throws {
        let (identity, host) = try await trusted()
        let channel = try await open(identity, .kk, host: host)
        let pad = String(repeating: "x", count: 120_000)
        await #expect(throws: RpcError(code: -32601, message: "method not found: nope.big", data: nil)) {
            try await channel.call("nope.big", .object(["pad": .string(pad)]))
        }
        await channel.close()
    }

    @Test func aWrongHostKeyIsHandshakeFailed() async throws {
        let wrong = Curve25519.KeyAgreement.PrivateKey().publicKey.rawRepresentation
        await #expect(throws: ChannelClosed(.known(.handshakeFailed))) {
            try await open(Identity(), .ik, key: wrong, host: try await machine())
        }
    }

    @Test func aWrongPrologueIsHandshakeFailed() async throws {
        let (identity, host) = try await trusted()
        let socket = URLSessionFrameSocket(url: try HostChannel.connectURL(server: server, hostId: host.hostId, ticket: try await api.ticket()))
        var initiator = try NoiseInitiator(pattern: .kk, identity: identity, remoteStatic: host.dialableKey!,
                                           prologue: try Prologue.make(pattern: .kk, hostId: "not-" + host.hostId, clientId: identity.clientId))
        await #expect(throws: ChannelClosed(.known(.handshakeFailed))) {
            try await HostChannel.open(socket: socket, hostId: host.hostId, clientId: identity.clientId, initiator: &initiator)
        }
    }

    @Test func aGarbageRecordIsDecryptFailed() async throws {
        let (identity, host) = try await trusted()
        let channel = try await open(identity, .kk, host: host)
        try await channel.sendRawFrameForTests(Data([FrameKind.transport.rawValue]) + Data(count: 40))
        #expect(await channel.waitForClose() == .known(.decryptFailed))
    }

    @Test func anUnknownFrameKindIsProtocolError() async throws {
        let (identity, host) = try await trusted()
        let channel = try await open(identity, .kk, host: host)
        try await channel.sendRawFrameForTests(Data([0x09, 0, 0, 0]))
        #expect(await channel.waitForClose() == .known(.protocolError))
    }

    @Test func aMessageThatIsNotJSONRPCIsProtocolError() async throws {
        let (identity, host) = try await trusted()
        let channel = try await open(identity, .kk, host: host)
        try await channel.sendMessageForTests(Data(#"{"hello":1}"#.utf8))
        #expect(await channel.waitForClose() == .known(.protocolError))
    }

    @Test func aSpentTicketIsRefused() async throws {
        let host = try await machine()
        let ticket = try await api.ticket()
        let first = try await HostChannel.open(server: server, hostId: host.hostId, hostKey: host.dialableKey!,
                                               identity: Identity(), pattern: .ik, ticket: ticket)
        await #expect(throws: TicketRefused()) {
            try await HostChannel.open(server: server, hostId: host.hostId, hostKey: host.dialableKey!,
                                       identity: Identity(), pattern: .ik, ticket: ticket)
        }
        await first.close()
    }

    @Test func anUnknownMachineIsHostOffline() async throws {
        await #expect(throws: ChannelClosed(.known(.hostOffline))) {
            try await HostChannel.open(server: server, hostId: "dev-nope", hostKey: Curve25519.KeyAgreement.PrivateKey().publicKey.rawRepresentation,
                                       identity: Identity(), pattern: .ik, ticket: try await api.ticket())
        }
    }

    @Test func theManagerTrustsThenReusesKK() async throws {
        let store = MemoryStore()
        let identity = Identity()
        let pins = PinStore(store: store)
        let host = try await machine()
        let manager = ConnectionManager.live(server: server, relay: api, identity: identity, pins: pins,
                                             identityToken: { identity.keyNonce })
        let conn = try await manager.connect(host.hostId)
        #expect(try await pins.pin(for: host.hostId)?.hostKey == host.hostKey)
        await conn.close()
        let again = try await manager.connect(host.hostId)
        _ = try await again.call("host.info", nil, timeout: .seconds(5))
        await again.close()
    }
}

/// Starts sessions on the dev machine so the app has something to show. Opt in with OUTPOST_SEED=1.
@Suite(.enabled(if: relayURL != nil && ProcessInfo.processInfo.environment["OUTPOST_SEED"] == "1"))
struct SeedDevMachine {
    @Test func seed() async throws {
        let api = RelayAPI(server: relayURL!, accessToken: { "dev" })
        let host = try #require(try await api.hosts().first { $0.dialableKey != nil })
        let identity = Identity()
        let channel = try await HostChannel.open(server: relayURL!, hostId: host.hostId, hostKey: host.dialableKey!,
                                                 identity: identity, pattern: .ik, ticket: try await api.ticket())
        _ = try await channel.call("auth.token", .object(["idToken": .string(identity.keyNonce)]))
        let home = try await channel.call("host.info")["host"]?["home"]?.stringValue ?? "/tmp"
        for (harness, prompt, title) in [("claude", "hang", "Refactor the relay writer"), ("claude", "ask", "Pick a database"),
                                         ("codex", "die", "Codex tour"), ("claude", "hello", "Explain the record layer"),
                                         ("codex", "hang", "Port the sessions feed")] {
            let command: JSONValue = .object([
                "id": .string(UUID().uuidString.lowercased()), "op": "session.start",
                "args": .object(["sessionId": .string("ses_\(UUID().uuidString.lowercased())"), "harness": .string(harness),
                                 "cwd": .string(home), "mode": "ask", "plan": false, "title": .string(title),
                                 "prompt": .string(prompt), "messageId": .string("msg_\(UUID().uuidString.lowercased())")]),
            ])
            _ = try await channel.call("command", command)
        }
        await channel.close()
    }
}
