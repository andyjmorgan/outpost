import CryptoKit
import Foundation
import Testing
@testable import OutpostTransport

struct IdentityTests {
    let identity = try! Identity(rawPrivateKey: Vectors.clientStaticPrivate)

    @Test func publicKey() {
        #expect(identity.publicKey == Vectors.clientStaticPublic)
    }

    @Test func clientId() {
        #expect(identity.clientId == Vectors.clientId)
    }

    @Test func keyNonce() {
        #expect(identity.keyNonce == Vectors.keyNonce)
    }

    @Test func hexIsStrict() {
        #expect(Data(hex: String(repeating: "a", count: 63), byteCount: 32) == nil)
        #expect(Data(hex: String(repeating: "g", count: 64), byteCount: 32) == nil)
        #expect(Data(hex: Vectors.hostStaticPublic.hex, byteCount: 32) == Vectors.hostStaticPublic)
    }
}

struct HandshakeTests {
    @Test(arguments: Vectors.all)
    func prologue(_ v: Vectors.Pattern) throws {
        let prologue = try Prologue.make(pattern: v.pattern, hostId: Vectors.hostId, clientId: Vectors.clientId)
        #expect(prologue == v.prologue)
        #expect(prologue.count == 91)
    }

    @Test func anOversizedHostIdThrowsInsteadOfTrapping() {
        #expect(throws: TransportError.protocolError) {
            try Prologue.make(pattern: .kk, hostId: String(repeating: "a", count: 65_536), clientId: Vectors.clientId)
        }
    }

    @Test(arguments: Vectors.all)
    func protocolNameIsUsedUnhashed(_ v: Vectors.Pattern) {
        #expect(v.pattern.protocolName.count == 32)
        let state = SymmetricState(protocolName: v.pattern.protocolName)
        #expect(state.h == v.pattern.protocolName)
    }

    @Test(arguments: Vectors.all)
    func message1MatchesAndIntermediatesMatch(_ v: Vectors.Pattern) throws {
        var initiator = try makeInitiator(v)
        let message1 = try initiator.writeMessage1()
        #expect(message1 == v.message1)
        #expect(message1.count == (v.pattern == .ik ? 96 : 48))
        _ = try initiator.readMessage2(v.message2)
        for (name, expected) in v.intermediates {
            #expect(initiator.transcript[name] == expected, "\(name)")
        }
    }

    @Test(arguments: Vectors.all)
    func splitKeysAndHandshakeHash(_ v: Vectors.Pattern) throws {
        var initiator = try makeInitiator(v)
        _ = try initiator.writeMessage1()
        let result = try initiator.readMessage2(v.message2)
        #expect(result.handshakeHash == v.handshakeHash)
        #expect(initiator.transcript["k1"] == v.k1)
        #expect(initiator.transcript["k2"] == v.k2)
    }

    @Test(arguments: Vectors.all)
    func everyBitFlipOfMessage2IsAHostKeyMismatch(_ v: Vectors.Pattern) throws {
        for byte in 0..<v.message2.count {
            for bit in 0..<8 {
                var tampered = v.message2
                tampered[byte] ^= 1 << bit
                var initiator = try makeInitiator(v)
                _ = try initiator.writeMessage1()
                #expect(throws: TransportError.hostKeyMismatch) { try initiator.readMessage2(tampered) }
            }
        }
    }

    @Test(arguments: Vectors.all)
    func wrongLengthMessage2IsAHostKeyMismatch(_ v: Vectors.Pattern) throws {
        for message in [v.message2.dropLast(), v.message2 + Data([0])] {
            var initiator = try makeInitiator(v)
            _ = try initiator.writeMessage1()
            #expect(throws: TransportError.hostKeyMismatch) { try initiator.readMessage2(Data(message)) }
        }
    }

    @Test(arguments: Vectors.all)
    func aDifferentHostKeyIsAHostKeyMismatch(_ v: Vectors.Pattern) throws {
        let otherHost = Curve25519.KeyAgreement.PrivateKey().publicKey.rawRepresentation
        var initiator = try NoiseInitiator(
            pattern: v.pattern,
            identity: Identity(rawPrivateKey: Vectors.clientStaticPrivate),
            remoteStatic: otherHost,
            prologue: v.prologue,
            ephemeral: .init(rawRepresentation: Vectors.clientEphemeralPrivate)
        )
        _ = try initiator.writeMessage1()
        #expect(throws: TransportError.hostKeyMismatch) { try initiator.readMessage2(v.message2) }
    }

    @Test func freshEphemeralEachHandshake() throws {
        let identity = try Identity(rawPrivateKey: Vectors.clientStaticPrivate)
        var a = try NoiseInitiator(pattern: .kk, identity: identity, remoteStatic: Vectors.hostStaticPublic, prologue: Vectors.kk.prologue)
        var b = try NoiseInitiator(pattern: .kk, identity: identity, remoteStatic: Vectors.hostStaticPublic, prologue: Vectors.kk.prologue)
        #expect(try a.writeMessage1().prefix(32) != b.writeMessage1().prefix(32))
    }

    @Test func message1CannotBeWrittenTwice() throws {
        var initiator = try makeInitiator(Vectors.ik)
        _ = try initiator.writeMessage1()
        #expect(throws: TransportError.protocolError) { try initiator.writeMessage1() }
    }
}

struct RecordVectorTests {
    @Test(arguments: Vectors.all)
    func clientRecordsMatch(_ v: Vectors.Pattern) throws {
        var tx = try handshake(v).send
        var single = RecordEncoder()
        let first = try single.records(for: Vectors.request)
        #expect(first.count == 1)

        #expect(first[0].prefix(5) == Data([0, 0, 0, 0, 1]))
        let second = [
            Data([0, 0, 0, 1, 0]) + Vectors.request.prefix(40),
            Data([0, 0, 0, 1, 1]) + Vectors.request.dropFirst(40),
        ]

        let sealed = try (first + second).map { try tx.seal($0) }
        #expect(sealed == v.clientRecords)
        #expect(sealed.map(\.count) == [113, 61, 73])
        #expect(tx.n == 3)
    }

    @Test(arguments: Vectors.all)
    func hostRecordOpens(_ v: Vectors.Pattern) throws {
        var rx = try handshake(v).receive
        let plaintext = try rx.open(v.hostRecord)
        #expect(plaintext.prefix(5) == Data([0, 0, 0, 0, 1]))
        var assembler = RecordAssembler()
        #expect(try assembler.accept(plaintext) == Vectors.response)
    }

    @Test(arguments: Vectors.all)
    func tamperedHostRecordFailsWithoutAdvancingTheCounter(_ v: Vectors.Pattern) throws {
        var rx = try handshake(v).receive
        for byte in stride(from: 0, to: v.hostRecord.count, by: 7) {
            var tampered = v.hostRecord
            tampered[byte] ^= 0x80
            #expect(throws: TransportError.decryptFailed) { try rx.open(tampered) }
            #expect(rx.n == 0)
        }
        #expect(throws: TransportError.decryptFailed) { try rx.open(Data(count: 15)) }
        _ = try rx.open(v.hostRecord)
        #expect(rx.n == 1)
    }

    @Test(arguments: Vectors.all)
    func replayedRecordFails(_ v: Vectors.Pattern) throws {
        var rx = try handshake(v).receive
        _ = try rx.open(v.hostRecord)
        #expect(throws: TransportError.decryptFailed) { try rx.open(v.hostRecord) }
    }
}

private func makeInitiator(_ v: Vectors.Pattern) throws -> NoiseInitiator {
    var initiator = try NoiseInitiator(
        pattern: v.pattern,
        identity: Identity(rawPrivateKey: Vectors.clientStaticPrivate),
        remoteStatic: Vectors.hostStaticPublic,
        prologue: v.prologue,
        ephemeral: .init(rawRepresentation: Vectors.clientEphemeralPrivate)
    )
    initiator.recordsTranscript = true
    return initiator
}

private func handshake(_ v: Vectors.Pattern) throws -> NoiseInitiator.Result {
    var initiator = try makeInitiator(v)
    _ = try initiator.writeMessage1()
    return try initiator.readMessage2(v.message2)
}
