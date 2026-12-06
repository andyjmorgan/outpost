import Foundation
import Testing
@testable import OutpostTransport

/// What a reporter told the server, and how many reports were on their way at once.
private actor Server {
    var told: [Bool] = []
    var asked = 0
    var inFlight = 0
    var mostInFlight = 0
    var takesLeases: Bool? = true
    var slow: Duration = .zero
    var failing = false

    func supported() -> Bool? {
        asked += 1
        return takesLeases
    }

    func send(_ active: Bool) async throws {
        inFlight += 1
        mostInFlight = max(mostInFlight, inFlight)
        defer { inFlight -= 1 }
        told.append(active)
        // Not cancellable, like a request the server already has.
        if slow > .zero { await Task { try? await Task.sleep(for: slow) }.value }
        if failing { throw URLError(.notConnectedToInternet) }
    }

    func set(takesLeases: Bool?) { self.takesLeases = takesLeases }
    func set(slow: Duration) { self.slow = slow }
    func set(failing: Bool) { self.failing = failing }
}

private let renew: Duration = .milliseconds(40)

private func reporter(_ server: Server) -> PresenceReporter {
    PresenceReporter(supported: { await server.supported() },
                     send: { try await server.send($0) },
                     pause: { _ in try await Task.sleep(for: renew) })
}

/// Waits until `ok`, or for two seconds.
private func eventually(_ ok: () async -> Bool) async -> Bool {
    for _ in 0..<200 {
        if await ok() { return true }
        try? await Task.sleep(for: .milliseconds(10))
    }
    return false
}

@Test func leaseIsRenewedEveryFifteenSeconds() {
    #expect(PresenceReporter.renewEvery == .seconds(15))
}

@Test func saysActiveAtOnceRenewsAndSaysAwayOnce() async {
    let server = Server()
    let presence = reporter(server)
    await presence.set(active: true)
    #expect(await eventually { await server.told.count >= 3 })
    #expect(await server.told.allSatisfy { $0 })
    await presence.set(active: false)
    await presence.settled()
    let told = await server.told
    #expect(told.last == false)
    #expect(told.filter { !$0 }.count == 1)
    // Away is said once, and then nothing.
    try? await Task.sleep(for: renew * 4)
    #expect(await server.told == told)
}

@Test func sayingTheSameAgainDoesNothing() async {
    let server = Server()
    let presence = reporter(server)
    // An app that starts in the background has no lease to give up.
    await presence.set(active: false)
    await presence.settled()
    #expect(await server.told.isEmpty)
    await presence.set(active: true)
    await presence.set(active: true)
    await presence.set(active: false)
    await presence.set(active: false)
    await presence.settled()
    #expect(await server.told.filter { !$0 }.count == 1)
}

@Test func awayNeverOvertakesAnActiveStillOnItsWay() async {
    let server = Server()
    await server.set(slow: .milliseconds(120))
    let presence = reporter(server)
    await presence.set(active: true)
    #expect(await eventually { await server.inFlight == 1 })
    await presence.set(active: false)
    await presence.settled()
    #expect(await server.told == [true, false])
    #expect(await server.mostInFlight == 1)
}

@Test func saysNothingToAServerFromBeforeLeases() async {
    let server = Server()
    await server.set(takesLeases: false)
    let presence = reporter(server)
    await presence.set(active: true)
    try? await Task.sleep(for: renew * 4)
    await presence.set(active: false)
    await presence.settled()
    #expect(await server.told.isEmpty)
    #expect(await server.asked == 1)
}

@Test func asksAgainWhenTheServerCouldNotBeAsked() async {
    let server = Server()
    await server.set(takesLeases: nil)
    let presence = reporter(server)
    await presence.set(active: true)
    #expect(await eventually { await server.asked >= 2 })
    #expect(await server.told.isEmpty)
    await server.set(takesLeases: true)
    #expect(await eventually { await !server.told.isEmpty })
    await presence.set(active: false)
    await presence.settled()
}

@Test func keepsRenewingAfterAReportFails() async {
    let server = Server()
    await server.set(failing: true)
    let presence = reporter(server)
    await presence.set(active: true)
    #expect(await eventually { await server.told.count >= 2 })
    await server.set(failing: false)
    await presence.set(active: false)
    await presence.settled()
    #expect(await server.told.last == false)
}
