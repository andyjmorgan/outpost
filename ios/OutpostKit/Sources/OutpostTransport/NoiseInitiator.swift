import CryptoKit
import Foundation

public enum NoisePattern: String, Sendable {
    case ik = "IK"
    case kk = "KK"

    var protocolName: Data { Data("Noise_\(rawValue)_25519_ChaChaPoly_SHA256".utf8) }
}

public enum Prologue {
    public static func make(pattern: NoisePattern, hostId: String, clientId: String) throws -> Data {
        var out = Data()
        for field in ["outpost/1", pattern.rawValue, hostId, clientId] {
            let bytes = Data(field.utf8)
            guard bytes.count <= Int(UInt16.max) else { throw TransportError.protocolError }
            out.append(UInt8(bytes.count >> 8))
            out.append(UInt8(bytes.count & 0xff))
            out.append(bytes)
        }
        return out
    }
}

struct SymmetricState {
    private(set) var h: Data
    private(set) var ck: Data
    private(set) var cipher: CipherState?

    /// Both protocol names are exactly 32 bytes, so `h` is the name itself, not its hash.
    init(protocolName: Data) {
        precondition(protocolName.count == 32)
        h = protocolName
        ck = protocolName
    }

    var k: Data? { cipher.map { $0.key.withUnsafeBytes { Data($0) } } }

    mutating func mixHash(_ data: Data) {
        h = Data(SHA256.hash(data: h + data))
    }

    mutating func mixKey(_ ikm: Data) {
        let (newCk, k) = Self.hkdf(ck, ikm)
        ck = newCk
        cipher = CipherState(key: k)
    }

    mutating func encryptAndHash(_ plaintext: Data) throws -> Data {
        guard var c = cipher else { throw TransportError.protocolError }
        let ciphertext = try c.seal(plaintext, ad: h)
        cipher = c
        mixHash(ciphertext)
        return ciphertext
    }

    mutating func decryptAndHash(_ ciphertext: Data) throws -> Data {
        guard var c = cipher else { throw TransportError.protocolError }
        let plaintext = try c.open(ciphertext, ad: h)
        cipher = c
        mixHash(ciphertext)
        return plaintext
    }

    func split() -> (Data, Data) {
        Self.hkdf(ck, Data())
    }

    private static func hkdf(_ chainingKey: Data, _ ikm: Data) -> (Data, Data) {
        let temp = Data(HMAC<SHA256>.authenticationCode(for: ikm, using: SymmetricKey(data: chainingKey)))
        let tempKey = SymmetricKey(data: temp)
        let out1 = Data(HMAC<SHA256>.authenticationCode(for: Data([0x01]), using: tempKey))
        let out2 = Data(HMAC<SHA256>.authenticationCode(for: out1 + Data([0x02]), using: tempKey))
        return (out1, out2)
    }
}

/// The client side of an Outpost Noise IK or KK handshake. The host is always the responder.
public struct NoiseInitiator {
    public struct Result: Sendable {
        public var send: CipherState
        public var receive: CipherState
        public let handshakeHash: Data
    }

    let pattern: NoisePattern
    private let identity: Identity
    private let remoteStatic: Data
    private var ephemeral: Curve25519.KeyAgreement.PrivateKey?
    private var state: SymmetricState
    private var sentFirstMessage = false

    /// Named intermediate values, recorded only when `recordsTranscript` is set. Tests compare them to the vectors.
    var transcript: [String: Data] = [:]
    var recordsTranscript = false

    public init(pattern: NoisePattern, identity: Identity, remoteStatic: Data, prologue: Data) throws {
        try self.init(pattern: pattern, identity: identity, remoteStatic: remoteStatic, prologue: prologue,
                      ephemeral: Curve25519.KeyAgreement.PrivateKey())
    }

    init(pattern: NoisePattern, identity: Identity, remoteStatic: Data, prologue: Data,
         ephemeral: Curve25519.KeyAgreement.PrivateKey) throws {
        guard remoteStatic.count == 32 else { throw TransportError.hostKeyMismatch }
        self.pattern = pattern
        self.identity = identity
        self.remoteStatic = remoteStatic
        self.ephemeral = ephemeral
        state = SymmetricState(protocolName: pattern.protocolName)
        state.mixHash(prologue)
        if pattern == .kk { state.mixHash(identity.publicKey) }
        state.mixHash(remoteStatic)
    }

    /// Message 1: `e, es, [s,] ss`, with an empty payload.
    public mutating func writeMessage1() throws -> Data {
        guard !sentFirstMessage, let e = ephemeral else { throw TransportError.protocolError }
        sentFirstMessage = true
        note("h after pre-messages", state.h)
        let ePub = e.publicKey.rawRepresentation
        state.mixHash(ePub)
        state.mixKey(try e.dh(remoteStatic))
        note("ck after es", state.ck); note("k after es", state.k)
        var message = ePub
        if pattern == .ik {
            let encryptedStatic = try state.encryptAndHash(identity.publicKey)
            note("encrypted s", encryptedStatic)
            message += encryptedStatic
        }
        state.mixKey(try identity.dh(remoteStatic))
        note("ck after ss", state.ck); note("k after ss", state.k)
        message += try state.encryptAndHash(Data())
        note("h after msg1", state.h)
        return message
    }

    /// Message 2: `e, ee, se`. Any failure means the far end isn't the host whose key we hold.
    public mutating func readMessage2(_ message: Data) throws -> Result {
        guard sentFirstMessage, let e = ephemeral else { throw TransportError.protocolError }
        defer { ephemeral = nil }
        do {
            guard message.count == 48 else { throw TransportError.hostKeyMismatch }
            let re = message.prefix(32)
            state.mixHash(Data(re))
            state.mixKey(try e.dh(Data(re)))
            note("ck after ee", state.ck)
            state.mixKey(try identity.dh(Data(re)))
            note("ck after se", state.ck); note("k after se", state.k)
            guard try state.decryptAndHash(Data(message.suffix(16))).isEmpty else {
                throw TransportError.hostKeyMismatch
            }
        } catch {
            throw TransportError.hostKeyMismatch
        }
        let (k1, k2) = state.split()
        note("k1", k1); note("k2", k2)
        return Result(send: CipherState(key: k1), receive: CipherState(key: k2), handshakeHash: state.h)
    }

    private mutating func note(_ name: String, _ value: Data?) {
        if recordsTranscript, let value { transcript[name] = value }
    }
}
