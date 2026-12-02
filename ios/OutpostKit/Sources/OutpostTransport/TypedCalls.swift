import Foundation

extension HostConnection {
    /// Calls a catalogued method: a wrong method name or wrong params fail to compile.
    public func call<P, R>(_ method: HostMethod<P, R>, _ params: P, timeout: Duration = .seconds(30)) async throws -> R {
        let value = try await call(method.name, try Self.encode(params), timeout: timeout)
        return try value.decode(R.self)
    }

    public func call<R>(_ method: HostMethod<NoParams, R>, timeout: Duration = .seconds(30)) async throws -> R {
        try await call(method, NoParams(), timeout: timeout)
    }

    /// Notifications that decode as `P`. One that doesn't is dropped, so a newer host can't stall the stream.
    public func notifications<P>(_ notification: HostNotification<P>) async -> AsyncStream<P> {
        let raw = await notifications(notification.name)
        return AsyncStream { continuation in
            let task = Task {
                for await value in raw {
                    if let decoded = try? value.decode(P.self) { continuation.yield(decoded) }
                }
                continuation.finish()
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    public func notify<P>(_ notification: HostNotification<P>, _ params: P) async {
        await notify(notification.name, try? Self.encode(params))
    }

    /// Params are left out entirely when a method takes none.
    static func encode<P: Encodable>(_ params: P) throws -> JSONValue? {
        if params is NoParams { return nil }
        let value = try JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(params))
        return value == .null ? nil : value
    }
}
