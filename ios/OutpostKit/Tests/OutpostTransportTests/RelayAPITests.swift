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
    let request = try #require(Recorder.seen.last { $0.url?.path == "/api/v1/ws-ticket" })
    #expect(request.httpMethod == "POST")
    #expect(request.value(forHTTPHeaderField: "X-Outpost-Client") == "ios")
    #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer token")
}

@Test func githubCallsKeepTheirQuery() async throws {
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [GitHubStub.self]
    let api = RelayAPI(server: URL(string: "https://relay.test")!, accessToken: { "token" }, config: config)
    let repos = try await api.githubRepos("out post&x")
    #expect(repos.map(\.fullName) == ["acme/outpost"])
    #expect(try await api.githubBranches("acme/outpost") == ["main", "dev"])
    let urls = GitHubStub.seen.compactMap(\.url?.absoluteString)
    #expect(urls.contains("https://relay.test/api/v1/github/repos?q=out%20post%26x"))
    #expect(urls.contains("https://relay.test/api/v1/github/branches?repo=acme%2Foutpost"))
}

private final class GitHubStub: URLProtocol, @unchecked Sendable {
    nonisolated(unsafe) static var seen: [URLRequest] = []

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        Self.seen.append(request)
        let body = request.url?.path.hasSuffix("/branches") == true
            ? #"{"repo":{"fullName":"acme/outpost","defaultBranch":"main","private":false,"pushedAt":"2026-12-02T00:00:00Z"},"branches":["main","dev"]}"#
            : #"{"repos":[{"fullName":"acme/outpost","defaultBranch":"main","private":true,"pushedAt":"2026-12-02T00:00:00Z"}]}"#
        let response = HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}

@Test func pushInstallationsUseTheirOwnURL() async throws {
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [Recorder.self]
    let api = RelayAPI(server: URL(string: "https://relay.test")!, accessToken: { "token" }, config: config)
    let id = UUID(uuidString: "6F1C0D8E-0000-4000-8000-00000000ABCD")!
    try await api.registerPush(installation: id, token: "a1b2", environment: "production")
    let path = "/api/v1/push/installations/6f1c0d8e-0000-4000-8000-00000000abcd"
    let mine = { Recorder.seen.filter { $0.url?.path == path } }
    let put = try #require(mine().last)
    #expect(put.httpMethod == "PUT")
    let stream = try #require(put.httpBodyStream)
    stream.open()
    var data = Data()
    var buffer = [UInt8](repeating: 0, count: 512)
    while stream.hasBytesAvailable { let n = stream.read(&buffer, maxLength: 512); if n <= 0 { break }; data.append(buffer, count: n) }
    let body = try JSONSerialization.jsonObject(with: data) as? [String: String]
    #expect(body == ["token": "a1b2", "environment": "production"])
    try await api.unregisterPush(installation: id)
    #expect(mine().last?.httpMethod == "DELETE")
}

@Test func machineLevelsAndAccessEventsDecode() throws {
    let host = try JSONDecoder().decode(RelayHost.self, from: Data(#"{"hostId":"h1","enrolledAt":"2026-12-01T00:00:00Z","online":true,"level":"steer","access":"changed"}"#.utf8))
    #expect(host.level == "steer")
    #expect(host.access == "changed")
    let plain = try JSONDecoder().decode(RelayHost.self, from: Data(#"{"hostId":"h2","enrolledAt":"2026-12-01T00:00:00Z","online":false}"#.utf8))
    #expect(plain.level == nil)
    let event = try JSONDecoder().decode(AccessEvent.self, from: Data(#"{"at":"2026-12-04T00:00:00Z","source":"a","target":"b","class":"steer","method":"session.list","outcome":"refused:level","count":3}"#.utf8))
    #expect(event.outcome == "refused:level" && event.count == 3)
}
