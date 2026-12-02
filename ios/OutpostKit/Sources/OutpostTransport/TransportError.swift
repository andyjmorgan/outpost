import Foundation

/// A failure inside the secure channel, carrying the wire reason code.
public enum TransportError: Error, Equatable, Sendable {
    case hostKeyMismatch
    case decryptFailed
    case protocolError
    case messageTooLarge
    case emptyMessage

    public var reason: String {
        switch self {
        case .hostKeyMismatch: "host_key_mismatch"
        case .decryptFailed: "decrypt_failed"
        case .protocolError: "protocol_error"
        case .messageTooLarge: "message too large"
        case .emptyMessage: "empty message"
        }
    }
}
