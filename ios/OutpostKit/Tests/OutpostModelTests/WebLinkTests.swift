import Foundation
import Testing
@testable import OutpostModel

struct WebLinkTests {
    @Test(arguments: ["https://example.com", "HTTP://example.com/a"])
    func webPagesOpen(_ link: String) { #expect(WebLink.allows(URL(string: link)!)) }

    @Test(arguments: ["tel:123", "sms:1", "facetime:x", "shortcuts://run-shortcut?name=x", "file:///etc/passwd", "javascript:alert(1)", "outpost://auth"])
    func otherSchemesDoNot(_ link: String) { #expect(!WebLink.allows(URL(string: link)!)) }

    @Test(arguments: ["podcast://murmur.example/feed.xml", "maps://?q=x", "tel:123", "shortcuts://run-shortcut?name=x"])
    func otherAppsLinksAskFirst(_ link: String) { #expect(WebLink.asksFirst(URL(string: link)!)) }

    @Test(arguments: ["https://example.com", "file:///etc/passwd", "javascript:alert(1)", "data:text/html,x", "outpost://auth"])
    func webPagesAndUnsafeSchemesDoNotAsk(_ link: String) { #expect(!WebLink.asksFirst(URL(string: link)!)) }
}

struct WebLinkOriginTests {
    @Test func theOriginComesFirst() {
        #expect(WebLink.origin("https://Accounts.Example.com:8443/o/oauth2?x=" + String(repeating: "a", count: 500))
            == "https://accounts.example.com:8443")
        #expect(WebLink.origin("https://good.example@evil.example/login") == "https://evil.example")
        #expect(WebLink.origin("not a url") == nil)
    }

    @Test func aLinkCarryingUserInfoDoesNotOpen() {
        #expect(!WebLink.opens(URL(string: "https://good.example@evil.example/login")!))
        #expect(!WebLink.opens(URL(string: "https://u:p@evil.example/")!))
        #expect(WebLink.opens(URL(string: "https://evil.example/login")!))
    }
}
