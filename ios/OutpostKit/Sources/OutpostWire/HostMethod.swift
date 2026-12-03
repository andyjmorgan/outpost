import Foundation

/// A host method by name, with the params it takes and the result it returns.
public struct HostMethod<Params: Encodable & Sendable, Result: Decodable & Sendable>: Sendable {
    public let name: String
    /// The key scope the host requires, or nil for none.
    public let scope: String?

    public init(_ name: String, scope: String? = nil) {
        self.name = name
        self.scope = scope
    }
}

/// A notification by name, with its params.
public struct HostNotification<Params: Codable & Sendable>: Sendable {
    public let name: String

    public init(_ name: String) {
        self.name = name
    }
}

/// The params of a method that takes none. Encoded as nothing: the `params` member is left out.
public struct NoParams: Codable, Equatable, Sendable {
    public init() {}
}

/// Decodes a method's params and result without naming their types, for recorded traffic.
public struct MethodCodec: Sendable {
    public let decodeParams: @Sendable (Data) throws -> Void
    public let decodeResult: @Sendable (Data) throws -> Void

    public init<P, R>(_ method: HostMethod<P, R>) {
        decodeParams = { data in
            if P.self == NoParams.self { return }
            if let p = P.self as? Decodable.Type { _ = try JSONDecoder().decode(p, from: data) }
        }
        decodeResult = { _ = try JSONDecoder().decode(R.self, from: $0) }
    }
}

public struct NotificationCodec: Sendable {
    public let decodeParams: @Sendable (Data) throws -> Void

    public init<P>(_ notification: HostNotification<P>) {
        decodeParams = { _ = try JSONDecoder().decode(P.self, from: $0) }
    }
}
