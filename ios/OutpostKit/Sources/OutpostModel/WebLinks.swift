import Foundation

/// Links from session content and machines are untrusted: only web pages open.
public enum WebLink {
    public static func allows(_ url: URL) -> Bool {
        ["http", "https"].contains(url.scheme?.lowercased() ?? "")
    }
}

extension WebLink {
    /// A link with a user or password in it can pass off one site as another: it is shown but not opened.
    public static func opens(_ url: URL) -> Bool {
        allows(url) && url.host() != nil && url.user() == nil && url.password() == nil
    }

    /// Another app's link, such as podcast: or maps:, which opens only after the person agrees.
    public static func asksFirst(_ url: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased(), !allows(url) else { return false }
        return !["file", "javascript", "data", "about", "blob", "outpost"].contains(scheme)
    }

    /// scheme://host[:port], which a long link must not push out of sight.
    public static func origin(_ link: String) -> String? {
        guard let parts = URLComponents(string: link), let scheme = parts.scheme, let host = parts.host, !host.isEmpty else { return nil }
        return "\(scheme.lowercased())://\(host.lowercased())" + (parts.port.map { ":\($0)" } ?? "")
    }
}
