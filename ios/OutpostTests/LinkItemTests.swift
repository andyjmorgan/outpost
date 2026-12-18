import XCTest
@testable import Outpost

final class LinkItemTests: XCTestCase {
    @MainActor
    func testCallbackAcceptsFullAndSchemelessLoopbackAddresses() {
        XCTAssertEqual(
            LoginLinkCard.callback("http://localhost:36899/callback?code=abc&state=xyz", port: 36899),
            .success("/callback?code=abc&state=xyz")
        )
        XCTAssertEqual(
            LoginLinkCard.callback("127.0.0.1:36899/callback?state=gJK3oWUHQbhqw6eH&code=abc", port: 36899),
            .success("/callback?state=gJK3oWUHQbhqw6eH&code=abc")
        )
        XCTAssertEqual(
            LoginLinkCard.callback("localhost:36899/callback?code=abc", port: 36899),
            .success("/callback?code=abc")
        )
        XCTAssertEqual(
            LoginLinkCard.callback("LOCALHOST:36899/callback?code=abc#done", port: 36899),
            .success("/callback?code=abc")
        )
        XCTAssertEqual(
            LoginLinkCard.callback("[::1]:36899/callback?code=abc", port: 36899),
            .success("/callback?code=abc")
        )
        XCTAssertEqual(
            LoginLinkCard.callback("http://[::1]:36899/callback?code=abc", port: 36899),
            .success("/callback?code=abc")
        )
        XCTAssertEqual(
            LoginLinkCard.callback("  127.0.0.1:36899?code=abc%2F1 \n", port: 36899),
            .success("/?code=abc%2F1")
        )
    }

    @MainActor
    func testCallbackRejectsNonLoopbackWrongPortAndInvalidInput() {
        XCTAssertEqual(
            LoginLinkCard.callback("code=ac_9f1e3b2", port: 4321),
            .failure(.init(message: "That is not an address."))
        )
        XCTAssertEqual(
            LoginLinkCard.callback("127.0.0.1:8080/callback?code=abc", port: 4321),
            .failure(.init(message: "It should start with http://localhost:4321/"))
        )
        XCTAssertEqual(
            LoginLinkCard.callback("https://127.0.0.1:4321/callback?code=abc", port: 4321),
            .failure(.init(message: "It should start with http://localhost:4321/"))
        )
        XCTAssertEqual(
            LoginLinkCard.callback("http://example.com:4321/callback?code=abc", port: 4321),
            .failure(.init(message: "It should start with http://localhost:4321/"))
        )
        XCTAssertEqual(
            LoginLinkCard.callback("localhost.evil.com:4321/callback?code=abc", port: 4321),
            .failure(.init(message: "It should start with http://localhost:4321/"))
        )
    }
}
