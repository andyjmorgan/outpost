import CryptoKit
import Foundation

/// One direction of a Noise channel: a key and a u64 counter. The nonce is never on the wire; both ends count.
public struct CipherState: Sendable {
    let key: SymmetricKey
    private(set) var n: UInt64 = 0

    init(key: Data) {
        self.key = SymmetricKey(data: key)
    }

    mutating func seal(_ plaintext: Data, ad: Data = Data()) throws -> Data {
        let box = try ChaChaPoly.seal(plaintext, using: key, nonce: Self.nonce(n), authenticating: ad)
        n += 1
        return box.ciphertext + box.tag
    }

    /// The counter advances only on success, so a tampered record leaves the state unchanged.
    mutating func open(_ ciphertext: Data, ad: Data = Data()) throws -> Data {
        guard ciphertext.count >= 16 else { throw TransportError.decryptFailed }
        do {
            let box = try ChaChaPoly.SealedBox(
                nonce: Self.nonce(n),
                ciphertext: ciphertext.dropLast(16),
                tag: ciphertext.suffix(16)
            )
            let plaintext = try ChaChaPoly.open(box, using: key, authenticating: ad)
            n += 1
            return plaintext
        } catch {
            throw TransportError.decryptFailed
        }
    }

    static func nonce(_ n: UInt64) -> ChaChaPoly.Nonce {
        let bytes = Data(count: 4) + withUnsafeBytes(of: n.littleEndian) { Data($0) }
        return try! ChaChaPoly.Nonce(data: bytes)
    }
}
