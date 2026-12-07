import Foundation

/// Why a channel ended. Unknown codes from a newer host or relay are kept verbatim.
public enum CloseReason: Equatable, Hashable, Sendable, CustomStringConvertible {
    case known(Known)
    case other(String)

    public enum Known: String, Sendable, CaseIterable {
        case signedOut = "signed_out"
        case browserKeyChanged = "browser_key_changed"
        case clockSkew = "clock_skew"
        case noIdentityToken = "no_identity_token"
        case hostOffline = "host_offline"
        case notYours = "not_yours"
        case notTrusted = "not_trusted"
        case approvalRequired = "approval_required"
        case revoked
        case hostKeyChanged = "host_key_changed"
        case hostKeyMismatch = "host_key_mismatch"
        case handshakeFailed = "handshake_failed"
        case decryptFailed = "decrypt_failed"
        case hostGone = "host_gone"
        case relayMoved = "relay_moved"
        case signInToPair = "sign_in_to_pair"
        case backpressure
        case protocolError = "protocol_error"
        case timeout
        case grantExpired = "grant_expired"
        case unknownClient = "unknown_client"
        case socketClosed = "socket_closed"
        /// Never sent by the server: the shared v2 socket ended.
        case sharedSocketClosed = "shared_socket_closed"
        case closed
        case serverError = "server_error"
        case localClose = "local_close"
    }

    public init(code: String) {
        self = Known(rawValue: code).map(CloseReason.known) ?? .other(code)
    }

    public static func error(_ message: String) -> CloseReason { .other("error: \(message)") }

    public var code: String {
        switch self {
        case .known(let k): k.rawValue
        case .other(let s): s
        }
    }

    public var description: String { code }

    /// Never retried automatically.
    public var isFinal: Bool {
        guard case .known(let k) = self else { return false }
        switch k {
        case .signedOut, .browserKeyChanged, .clockSkew, .noIdentityToken, .notYours, .notTrusted,
             .approvalRequired, .hostKeyChanged, .hostKeyMismatch, .handshakeFailed, .signInToPair:
            return true
        default:
            return false
        }
    }

    public var message: String {
        guard case .known(let k) = self else { return Self.unexpected }
        return switch k {
        case .signedOut: "Your sign-in has expired. Sign in again."
        case .browserKeyChanged: "This device’s security key has changed, so the machine cannot recognise it. Sign out and in again."
        case .clockSkew: "This device’s clock looks wrong, so your sign-in appears expired. Check the date and time, then try again."
        case .noIdentityToken: "Your sign-in did not include the proof a machine needs. Sign out and in again."
        case .hostOffline: "This machine is offline. It will reconnect by itself when it is back on the network."
        case .notYours: "This machine is not on your account."
        case .notTrusted, .approvalRequired: "This machine did not accept your sign-in. It may be enrolled to a different account."
        case .revoked: "This device was removed on the machine. Reconnecting…"
        case .hostKeyChanged: "This machine is using a different key than the last time this device connected to it."
        case .hostKeyMismatch, .handshakeFailed: "The secure connection could not be set up. Nothing was sent."
        case .decryptFailed: "The encrypted connection was corrupted in transit and has been closed."
        case .hostGone: "The machine went offline."
        case .relayMoved: "The connection is moving to another server. It will be back in a moment."
        case .signInToPair: "Sign in again to add this machine. This device’s sign-in is too old for a machine it hasn’t met."
        case .backpressure: "This connection fell too far behind and was closed."
        default: Self.unexpected
        }
    }

    static let unexpected = "The connection closed unexpectedly."
}

/// A channel ended, or was already closed when a call was made.
public struct ChannelClosed: Error, Equatable, Sendable {
    public let reason: CloseReason
    public init(_ reason: CloseReason) { self.reason = reason }
}

/// A JSON-RPC error from the machine. Branch on `code`; `message` is prose for people.
public struct RpcError: Error, Equatable, Sendable {
    public let code: Int
    public let message: String
    public let data: JSONValue?

    public init(code: Int, message: String, data: JSONValue? = nil) {
        self.code = code
        self.message = message
        self.data = data
    }
}

public struct CallTimedOut: Error, Equatable, Sendable {
    public let method: String
    public init(method: String) { self.method = method }
}
