import Foundation

/// Tells the server whether someone is using this app, as a short lease it renews.
///
/// The server leaves the phone alone while a person can see a request in an app. An open
/// socket does not show that: the system keeps one alive for a while after the app leaves
/// the screen. So the app says so itself (`PUT /api/v1/presence`): `active` while it is in
/// front, sent again every 15 seconds, and `away` once when it is not. The server keeps a
/// lease for 45 seconds, so an app that is killed or loses the network stops counting
/// without saying anything.
public actor PresenceReporter {
    /// How often an app in front renews its lease.
    public static let renewEvery: Duration = .seconds(15)

    private let supported: @Sendable () async -> Bool?
    private let send: @Sendable (_ active: Bool) async throws -> Void
    private let pause: @Sendable (Duration) async throws -> Void

    private var active = false
    /// Whether the server takes leases. Nil until it could be asked.
    private var takesLeases: Bool?
    private var work: Task<Void, Never>?

    /// - Parameters:
    ///   - supported: whether the server takes leases, or nil when it could not be asked.
    ///   - send: tells the server; throws when it could not be told.
    ///   - pause: waits between renewals. A test stands in for it.
    public init(supported: @escaping @Sendable () async -> Bool?,
                send: @escaping @Sendable (_ active: Bool) async throws -> Void,
                pause: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) }) {
        self.supported = supported
        self.send = send
        self.pause = pause
    }

    /// Call when the app comes to the front or leaves it. Saying the same again does nothing.
    public func set(active now: Bool) {
        guard now != active else { return }
        active = now
        // One report at a time, in order: an `active` still on its way must not land after the
        // `away` that follows it and leave a lease standing.
        let before = work
        before?.cancel()
        work = Task {
            await before?.value
            await self.report(now)
        }
    }

    /// Resolves once everything said so far has been sent. Before the system suspends the app,
    /// wait for this so the last `away` gets out.
    public func settled() async {
        await work?.value
    }

    private func report(_ now: Bool) async {
        guard now else {
            await tell(false)
            return
        }
        while !Task.isCancelled {
            await tell(true)
            // A cancelled wait throws: the app left the front, and `away` is next.
            do { try await pause(Self.renewEvery) } catch { return }
        }
    }

    private func tell(_ now: Bool) async {
        if takesLeases == nil { takesLeases = await supported() }
        // An older server has nothing to tell. One that could not be asked is asked again at
        // the next renewal.
        guard takesLeases == true else { return }
        // A report that fails is not retried here. An active one is sent again at the next
        // renewal; an away one is not needed, because the lease it would end runs out.
        try? await send(now)
    }
}
