import Foundation
import ImageIO
import UniformTypeIdentifiers

/// Who sent an agent's notification, as the relay put it on the push (`agent`), for the
/// notification service extension to show as a message from them.
///
/// Only a push about a session carries one, and only when the owner turned on "Agent icons in
/// notifications". A named agent has its icon; any other session has none and gets a generic one.
public struct PushSender: Equatable, Sendable {
    public let name: String
    /// The agent's icon. Nil: draw the generic one.
    public let iconURL: URL?
    /// The session, which for a named agent is the agent: one conversation each.
    public let conversation: String

    public static let maxName = 64
    public static let maxIconURL = 512

    /// Nil when the push names no sender, or names one the relay should not have passed.
    public init?(_ info: [AnyHashable: Any]) {
        guard let agent = info["agent"] as? [String: Any],
              let name = (agent["name"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines),
              !name.isEmpty, name.count <= Self.maxName,
              let session = info["sessionId"] as? String, !session.isEmpty, session.utf8.count <= 128 else { return nil }
        self.name = name
        self.conversation = session
        if let raw = agent["iconUrl"] {
            guard let text = raw as? String, let url = Self.iconURL(text) else { return nil }
            iconURL = url
        } else {
            iconURL = nil
        }
    }

    public init(name: String, iconURL: URL?, conversation: String) {
        self.name = name
        self.iconURL = iconURL
        self.conversation = conversation
    }

    /// An icon the extension may fetch: an absolute https URL with a host and no user name.
    static func iconURL(_ text: String) -> URL? {
        guard !text.isEmpty, text.utf8.count <= maxIconURL, let url = URL(string: text),
              url.scheme?.lowercased() == "https", let host = url.host, !host.isEmpty, url.user == nil else { return nil }
        return url
    }
}

/// What the extension does with a push.
public enum PushPresentation: Equatable, Sendable {
    /// Deliver it exactly as it arrived.
    case plain
    /// Show it as a message from sender. Image is a PNG of the agent's icon; nil for the generic icon.
    case message(PushSender, image: Data?)
}

/// Limits on fetching an agent's icon inside the extension, which has little time and memory.
public enum PushIcon {
    /// Bytes the download may be.
    public static let maxBytes = 1 << 20
    /// Seconds the fetch may take, well inside the extension's own 30.
    public static let timeout: TimeInterval = 5
    /// Pixels on the longer side of the image handed to the system.
    public static let maxPixels = 256

    /// Fetches what the sender's push says to show. Any failure with an icon is `.plain`: an
    /// agent's notification without its icon is the ordinary one, never a generic stand-in.
    public static func presentation(for info: [AnyHashable: Any],
                                    fetch: @Sendable (URLRequest) async throws -> (Data, URLResponse)) async -> PushPresentation {
        guard let sender = PushSender(info) else { return .plain }
        guard let url = sender.iconURL else { return .message(sender, image: nil) }
        var request = URLRequest(url: url, cachePolicy: .returnCacheDataElseLoad, timeoutInterval: timeout)
        request.setValue("image/png, image/jpeg, image/*;q=0.8", forHTTPHeaderField: "Accept")
        guard let (data, response) = try? await fetch(request), let png = accept(data, response) else { return .plain }
        return .message(sender, image: png)
    }

    /// A fetch for `presentation` that stops reading once the answer is over maxBytes, so a
    /// large or endless one never fills the extension's memory. No cookies, nothing kept.
    public static func download(_ request: URLRequest) async throws -> (Data, URLResponse) {
        let (bytes, response) = try await session.bytes(for: request)
        guard response.expectedContentLength <= Int64(maxBytes) else { throw URLError(.dataLengthExceedsMaximum) }
        var data = Data()
        data.reserveCapacity(min(Int(max(response.expectedContentLength, 0)), maxBytes))
        for try await byte in bytes {
            data.append(byte)
            if data.count > maxBytes { throw URLError(.dataLengthExceedsMaximum) }
        }
        return (data, response)
    }

    private static let session: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = timeout
        config.timeoutIntervalForResource = timeout
        config.waitsForConnectivity = false
        config.httpShouldSetCookies = false
        config.httpCookieAcceptPolicy = .never
        config.urlCache = nil
        return URLSession(configuration: config)
    }()

    /// The icon as a small PNG, when the answer is a successful https one, within the size
    /// limit, and an image ImageIO can read (an SVG is not).
    public static func accept(_ data: Data, _ response: URLResponse) -> Data? {
        guard let http = response as? HTTPURLResponse, (200..<300).contains(http.statusCode),
              http.url?.scheme?.lowercased() == "https",
              !data.isEmpty, data.count <= maxBytes,
              response.expectedContentLength <= Int64(maxBytes) else { return nil }
        return thumbnail(data)
    }

    /// Decodes at most maxPixels on a side, so a large image never fills the extension's memory.
    static func thumbnail(_ data: Data) -> Data? {
        let sourceOptions: [CFString: Any] = [kCGImageSourceShouldCache: false]
        let thumbnailOptions: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: maxPixels,
            kCGImageSourceShouldCacheImmediately: true,
        ]
        guard let source = CGImageSourceCreateWithData(data as CFData, sourceOptions as CFDictionary),
              CGImageSourceGetCount(source) > 0,
              let image = CGImageSourceCreateThumbnailAtIndex(source, 0, thumbnailOptions as CFDictionary) else { return nil }
        let out = NSMutableData()
        guard let dest = CGImageDestinationCreateWithData(out as CFMutableData, UTType.png.identifier as CFString, 1, nil) else { return nil }
        CGImageDestinationAddImage(dest, image, nil)
        return CGImageDestinationFinalize(dest) ? out as Data : nil
    }
}
