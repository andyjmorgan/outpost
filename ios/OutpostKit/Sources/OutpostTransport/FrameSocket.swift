import Foundation

enum FrameKind: UInt8 {
    case open = 0x01
    case handshake = 0x02
    case transport = 0x03
    case close = 0x04
}

/// One machine's frames: a channel of the relay socket. A protocol so the channel can be driven by a fake in tests.
protocol FrameSocket: Sendable {
    func send(_ frame: Data) async throws
    /// The next binary message. Throws `SocketEnded` when the socket ends without one.
    func receive() async throws -> Data
    func close()
}

struct SocketEnded: Error {
    /// The HTTP status of a refused upgrade, when there was one.
    let httpStatus: Int?
}
