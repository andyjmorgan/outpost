import Foundation

enum FrameKind: UInt8 {
    case open = 0x01
    case handshake = 0x02
    case transport = 0x03
    case close = 0x04
}

/// A binary WebSocket to the relay. A protocol so the channel can be driven by a fake in tests.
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

final class URLSessionFrameSocket: FrameSocket, @unchecked Sendable {
    private let task: URLSessionWebSocketTask

    static let session: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        config.waitsForConnectivity = false
        config.timeoutIntervalForRequest = 15
        return URLSession(configuration: config)
    }()

    init(url: URL) {
        var request = URLRequest(url: url)
        request.setValue("ios", forHTTPHeaderField: "X-Outpost-Client")
        task = Self.session.webSocketTask(with: request)
        task.maximumMessageSize = 1_048_576
        task.resume()
    }

    func send(_ frame: Data) async throws {
        do {
            try await task.send(.data(frame))
        } catch {
            throw SocketEnded(httpStatus: status)
        }
    }

    func receive() async throws -> Data {
        while true {
            let message: URLSessionWebSocketTask.Message
            do {
                message = try await task.receive()
            } catch {
                throw SocketEnded(httpStatus: status)
            }
            if case .data(let data) = message { return data }
        }
    }

    func close() {
        task.cancel(with: .normalClosure, reason: nil)
    }

    private var status: Int? {
        guard let http = task.response as? HTTPURLResponse, http.statusCode != 101 else { return nil }
        return http.statusCode
    }
}
