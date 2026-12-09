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
    let request = try #require(Recorder.seen.last { $0.url?.path == "/api/v2/ws-ticket" })
    #expect(request.httpMethod == "POST")
    #expect(request.value(forHTTPHeaderField: "X-Outpost-Client") == "ios")
    #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer token")
}

@Test func presenceIsALeaseForThisInstall() async throws {
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [PresenceStub.self]
    let api = RelayAPI(server: URL(string: "https://relay.test")!, accessToken: { "token" }, config: config)
    let client = try #require(UUID(uuidString: "9DA6C920-0D50-4FC6-8D01-DEE465E4F184"))
    try await api.putPresence(client: client, active: true)
    try await api.putPresence(client: client, active: false)
    #expect(PresenceStub.seen.count == 2)
    for request in PresenceStub.seen {
        #expect(request.httpMethod == "PUT")
        #expect(request.url?.absoluteString == "https://relay.test/api/v1/presence")
        #expect(request.value(forHTTPHeaderField: "Content-Type") == "application/json")
        #expect(request.value(forHTTPHeaderField: "Authorization") == "Bearer token")
    }
    #expect(PresenceStub.bodies == [
        ["client": "9da6c920-0d50-4fc6-8d01-dee465e4f184", "kind": "ios", "state": "active"],
        ["client": "9da6c920-0d50-4fc6-8d01-dee465e4f184", "kind": "ios", "state": "away"],
    ])
}

private final class PresenceStub: URLProtocol, @unchecked Sendable {
    nonisolated(unsafe) static var seen: [URLRequest] = []
    nonisolated(unsafe) static var bodies: [[String: String]] = []

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        Self.seen.append(request)
        // URLSession hands a protocol the body as a stream.
        var data = request.httpBody ?? Data()
        if let stream = request.httpBodyStream {
            stream.open()
            var buffer = [UInt8](repeating: 0, count: 1024)
            while stream.hasBytesAvailable {
                let read = stream.read(&buffer, maxLength: buffer.count)
                if read <= 0 { break }
                data.append(buffer, count: read)
            }
            stream.close()
        }
        Self.bodies.append((try? JSONDecoder().decode([String: String].self, from: data)) ?? [:])
        let response = HTTPURLResponse(url: request.url!, statusCode: 204, httpVersion: nil, headerFields: nil)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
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

@Test func githubStatusEnabledOnlyWhenConnectedOrAwaitingReconnect() throws {
    let disconnected = try JSONDecoder().decode(GitHubStatus.self, from: Data(#"{"available":true,"connected":false}"#.utf8))
    #expect(!disconnected.enabled)
    let unavailable = try JSONDecoder().decode(GitHubStatus.self, from: Data(#"{"available":false,"connected":true}"#.utf8))
    #expect(!unavailable.enabled)
    let connected = try JSONDecoder().decode(GitHubStatus.self, from: Data(#"{"available":true,"connected":true,"login":"octo"}"#.utf8))
    #expect(connected.enabled)
    let reconnect = try JSONDecoder().decode(GitHubStatus.self, from: Data(#"{"available":true,"connected":false,"needsReconnect":true,"login":"octo"}"#.utf8))
    #expect(reconnect.needsReconnect == true)
    #expect(reconnect.enabled)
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

@Test func machineLevelsDecode() throws {
    let host = try JSONDecoder().decode(RelayHost.self, from: Data(#"{"hostId":"h1","enrolledAt":"2026-12-01T00:00:00Z","online":true,"level":"steer","access":"changed"}"#.utf8))
    #expect(host.level == "steer")
    #expect(host.steers)
    #expect(host.access == "changed")
    let terminal = try JSONDecoder().decode(RelayHost.self, from: Data(#"{"hostId":"h3","enrolledAt":"2026-12-01T00:00:00Z","online":true,"level":"terminal"}"#.utf8))
    #expect(terminal.steers)
    let plain = try JSONDecoder().decode(RelayHost.self, from: Data(#"{"hostId":"h2","enrolledAt":"2026-12-01T00:00:00Z","online":false}"#.utf8))
    #expect(plain.level == nil)
    #expect(!plain.steers)
}

@Test func aTerminalLevelIsSentAsSteer() async throws {
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [Recorder.self]
    let api = RelayAPI(server: URL(string: "https://relay.test")!, accessToken: { "token" }, config: config)
    try await api.setLevel("lvl-host", to: "terminal")
    let put = try #require(Recorder.seen.last { $0.url?.path == "/api/v1/devices/lvl-host/level" })
    let stream = try #require(put.httpBodyStream)
    stream.open()
    var data = Data()
    var buffer = [UInt8](repeating: 0, count: 512)
    while stream.hasBytesAvailable { let n = stream.read(&buffer, maxLength: 512); if n <= 0 { break }; data.append(buffer, count: n) }
    #expect(try JSONSerialization.jsonObject(with: data) as? [String: String] == ["level": "steer"])
}

@Test func featureOptionsListAndSet() async throws {
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [FeatureStub.self]
    let api = RelayAPI(server: URL(string: "https://relay.test")!, accessToken: { "token" }, config: config)
    let options = try await api.featureOptions()
    #expect(options.map(\.name) == ["beta"])
    #expect(options.first?.on == false && options.first?.choice == nil && options.first?.reload == true)
    let after = try await api.setFeatureOption("beta", on: true)
    #expect(after.first?.choice == true)
    let put = try #require(FeatureStub.seen.last)
    #expect(put.httpMethod == "PUT")
    #expect(put.url?.path == "/api/v1/features/options/beta")
    #expect(put.value(forHTTPHeaderField: "Content-Type") == "application/json")
}

private final class FeatureStub: URLProtocol, @unchecked Sendable {
    nonisolated(unsafe) static var seen: [URLRequest] = []

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        Self.seen.append(request)
        let body = request.httpMethod == "PUT"
            ? #"{"features":[{"name":"beta","label":"Beta","perUser":true,"enabledByDefault":false,"reload":true,"on":true,"choice":true}]}"#
            : #"{"features":[{"name":"beta","label":"Beta","perUser":true,"enabledByDefault":false,"reload":true,"on":false}]}"#
        let response = HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}
