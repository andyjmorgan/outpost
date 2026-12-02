import Foundation
import Testing
@testable import OutpostTransport

private final class Recorder: URLProtocol, @unchecked Sendable {
    nonisolated(unsafe) static var seen: [URLRequest] = []

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        Self.seen.append(request)
        let response = HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(#"{"ticket":"t1"}"#.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}

@Test func wsTicketSaysTheClientIsIOS() async throws {
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [Recorder.self]
    let api = RelayAPI(server: URL(string: "https://relay.test")!, accessToken: { "token" }, config: config)
    #expect(try await api.ticket() == "t1")
    let request = try #require(Recorder.seen.last)
    #expect(request.httpMethod == "POST")
    #expect(request.url?.path == "/api/v1/ws-ticket")
    #expect(request.value(forHTTPHeaderField: "X-Outpost-Client") == "ios")
    #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer token")
}
