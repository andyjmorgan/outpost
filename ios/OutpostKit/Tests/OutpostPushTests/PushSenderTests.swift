import Foundation
import Testing
@testable import OutpostPush
import ImageIO
import CoreGraphics

private let session = "agent_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
private let icon = "https://s3.andrewmorgan.ai/mcp-icons/devops-256.png"

private func info(_ agent: [String: Any]?) -> [AnyHashable: Any] {
    var info: [AnyHashable: Any] = ["aps": ["alert": ["title": "DevOps", "body": "Deploy finished."]], "hostId": "m", "sessionId": session]
    if let agent { info["agent"] = agent }
    return info
}

/// A 1x1 PNG.
private let pixel = Data(base64Encoded: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")!

private func answer(_ data: Data, status: Int = 200, url: String = icon, length: Int? = nil)
    -> @Sendable (URLRequest) async throws -> (Data, URLResponse) {
    { request in
        #expect(request.url?.absoluteString == icon)
        #expect(request.timeoutInterval == PushIcon.timeout)
        var headers = ["Content-Type": "image/png"]
        if let length { headers["Content-Length"] = String(length) }
        return (data, HTTPURLResponse(url: URL(string: url)!, statusCode: status, httpVersion: "HTTP/1.1", headerFields: headers)!)
    }
}

private let unreachable: @Sendable (URLRequest) async throws -> (Data, URLResponse) = { _ in
    Issue.record("fetched an icon it should not have")
    throw URLError(.badURL)
}

@Test func parsesTheSender() throws {
    let named = try #require(PushSender(info(["name": "DevOps", "iconUrl": icon])))
    #expect(named == PushSender(name: "DevOps", iconURL: URL(string: icon), conversation: session))
    let plain = try #require(PushSender(info(["name": " Claude Code "])))
    #expect(plain.name == "Claude Code" && plain.iconURL == nil)
}

@Test func refusesASenderTheRelayShouldNotHavePassed() {
    #expect(PushSender(info(nil)) == nil)                               // switch off: today's push
    #expect(PushSender(info(["iconUrl": icon])) == nil)                  // no name
    #expect(PushSender(info(["name": "  "])) == nil)
    #expect(PushSender(info(["name": String(repeating: "a", count: 65)])) == nil)
    #expect(PushSender(info(["name": 7])) == nil)
    for bad in ["http://i.example/a.png", "file:///etc/passwd", "data:image/png;base64,AAAA", "https://", "https://u:p@i.example/a.png",
                "https://i.example/" + String(repeating: "a", count: 500)] {
        #expect(PushSender(info(["name": "A", "iconUrl": bad])) == nil, "\(bad)")
    }
    var noSession = info(["name": "A"])
    noSession["sessionId"] = nil
    #expect(PushSender(noSession) == nil)
}

@Test func withoutAnIconTheGenericOneIsDrawn() async {
    let got = await PushIcon.presentation(for: info(["name": "Claude Code"]), fetch: unreachable)
    #expect(got == .message(PushSender(name: "Claude Code", iconURL: nil, conversation: session), image: nil))
}

@Test func withoutASenderThePushIsLeftAlone() async {
    #expect(await PushIcon.presentation(for: info(nil), fetch: unreachable) == .plain)
    #expect(await PushIcon.presentation(for: info(["name": "A", "iconUrl": "http://i.example/a.png"]), fetch: unreachable) == .plain)
}

@Test func theIconIsFetchedAndShrunk() async throws {
    let got = await PushIcon.presentation(for: info(["name": "DevOps", "iconUrl": icon]), fetch: answer(pixel))
    guard case let .message(sender, image) = got else { Issue.record("got \(got)"); return }
    #expect(sender.name == "DevOps")
    let png = try #require(image)
    #expect(png.starts(with: [0x89, 0x50, 0x4E, 0x47]))
}

@Test func anyIconFailureFallsBackToThePlainNotification() async {
    let named = info(["name": "DevOps", "iconUrl": icon])
    let failures: [@Sendable (URLRequest) async throws -> (Data, URLResponse)] = [
        { _ in throw URLError(.timedOut) },
        answer(pixel, status: 404),
        answer(pixel, url: "http://s3.andrewmorgan.ai/mcp-icons/devops-256.png"), // redirected off https
        answer(Data("<svg xmlns='http://www.w3.org/2000/svg'/>".utf8)),            // not an image ImageIO reads
        answer(Data()),
        answer(Data(count: PushIcon.maxBytes + 1)),
        answer(pixel, length: PushIcon.maxBytes + 1),
    ]
    for fetch in failures {
        #expect(await PushIcon.presentation(for: named, fetch: fetch) == .plain)
    }
}

@Test func aLargeIconIsScaledDown() throws {
    let side = 1024
    let context = try #require(CGContext(data: nil, width: side, height: side, bitsPerComponent: 8, bytesPerRow: 0,
                                         space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue))
    context.setFillColor(red: 0.31, green: 0.45, blue: 0.36, alpha: 1)
    context.fill(CGRect(x: 0, y: 0, width: side, height: side))
    let drawn = try #require(context.makeImage())
    let out = NSMutableData()
    let dest = try #require(CGImageDestinationCreateWithData(out as CFMutableData, "public.png" as CFString, 1, nil))
    CGImageDestinationAddImage(dest, drawn, nil)
    #expect(CGImageDestinationFinalize(dest))
    let small = try #require(PushIcon.thumbnail(out as Data))
    let source = try #require(CGImageSourceCreateWithData(small as CFData, nil))
    let props = try #require(CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any])
    #expect(props[kCGImagePropertyPixelWidth] as? Int == PushIcon.maxPixels)
}
