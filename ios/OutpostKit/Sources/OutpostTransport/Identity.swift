import CryptoKit
import Foundation

/// The device's X25519 static key. The Secure Enclave only holds P-256, so this lives in the Keychain as raw bytes.
public struct Identity: Sendable {
    let privateKey: Curve25519.KeyAgreement.PrivateKey

    public init() {
        privateKey = Curve25519.KeyAgreement.PrivateKey()
    }

    public init(rawPrivateKey: Data) throws {
        privateKey = try Curve25519.KeyAgreement.PrivateKey(rawRepresentation: rawPrivateKey)
    }

    public var rawPrivateKey: Data { privateKey.rawRepresentation }

    public var publicKey: Data { privateKey.publicKey.rawRepresentation }

    /// Hex of the first 16 bytes of SHA-256(public key). Goes in the Open frame and the prologue.
    public var clientId: String { Data(SHA256.hash(data: publicKey).prefix(16)).hex }

    /// The OIDC `nonce` that binds an ID token to this key.
    public var keyNonce: String { Data(SHA256.hash(data: publicKey)).base64URLNoPadding }

    func dh(_ peer: Data) throws -> Data {
        try privateKey.dh(peer)
    }
}

extension Curve25519.KeyAgreement.PrivateKey {
    /// Raw shared secret, as Noise feeds it to MixKey. CryptoKit throws on a low-order peer key.
    func dh(_ peer: Data) throws -> Data {
        let secret = try sharedSecretFromKeyAgreement(with: .init(rawRepresentation: peer))
        return secret.withUnsafeBytes { Data($0) }
    }
}
