import Foundation
import Testing
@testable import OutpostTransport

struct MCPPolicyTests {
    static let off = MCPLevel(enabled: false, steer: false)
    static let view = MCPLevel(enabled: true, steer: false)
    static let steer = MCPLevel(enabled: true, steer: true)

    static func state(_ level: MCPLevel, revision: Int = 3) -> McpState {
        McpState(enabled: level.enabled, steer: level.steer, fullAccess: level.steer, revision: revision, configured: true)
    }

    @Test func aRelayClaimingSteerNeverWidensAMachineOnItsOwn() {
        #expect(!MCPPolicy.onTrust(want: Self.steer, has: Self.state(Self.off), confirmed: nil))
        #expect(!MCPPolicy.unasked(want: Self.steer, has: Self.state(Self.off), confirmed: nil))
        #expect(!MCPPolicy.unasked(want: Self.steer, has: Self.state(Self.view), confirmed: Self.view))
        #expect(MCPPolicy.decide(want: Self.steer, has: Self.view, confirmed: Self.view) == .confirm)
    }

    @Test func wideningUpToWhatWasConfirmedHereIsApplied() {
        #expect(MCPPolicy.onTrust(want: Self.steer, has: Self.state(Self.off), confirmed: Self.steer))
        #expect(MCPPolicy.onTrust(want: Self.view, has: Self.state(Self.off), confirmed: Self.steer))
    }

    @Test func narrowingIsAlwaysApplied() {
        #expect(MCPPolicy.onTrust(want: Self.off, has: Self.state(Self.steer), confirmed: nil))
        #expect(MCPPolicy.unasked(want: Self.view, has: Self.state(Self.steer), confirmed: nil))
    }

    @Test func theSameLevelIsResentOnlyWithinWhatWasConfirmed() {
        #expect(MCPPolicy.unasked(want: Self.steer, has: Self.state(Self.steer), confirmed: Self.steer))
        #expect(!MCPPolicy.unasked(want: Self.steer, has: Self.state(Self.steer), confirmed: Self.view))
        #expect(!MCPPolicy.onTrust(want: Self.view, has: Self.state(Self.view), confirmed: Self.steer))
    }

    @Test func aNewerOffGoesToAMachineThatSaysOffAndNotOneThatTookIt() {
        #expect(MCPPolicy.offAgain(want: Self.off, revision: 4, has: Self.state(Self.off, revision: 3)))
        #expect(!MCPPolicy.offAgain(want: Self.off, revision: 3, has: Self.state(Self.off, revision: 3)))
        #expect(!MCPPolicy.offAgain(want: Self.view, revision: 4, has: Self.state(Self.off, revision: 3)))
        #expect(!MCPPolicy.offAgain(want: Self.off, revision: 4, has: Self.state(Self.steer, revision: 3)))
    }

    @Test func aNarrowingCarriesTheMachinesRevisionAndFullAccessFollowsSteer() {
        let off = MCPPolicy.message(Self.off, revision: 1, has: Self.state(Self.steer, revision: 9))
        #expect(off == McpSetting(enabled: false, steer: false, fullAccess: false, revision: 9))
        let steer = MCPPolicy.message(Self.steer, revision: 1, has: Self.state(Self.view, revision: 9))
        #expect(steer == McpSetting(enabled: true, steer: true, fullAccess: true, revision: 1))
    }

    @Test func theConfirmedLevelIsKeptPerAccount() throws {
        let defaults = try #require(UserDefaults(suiteName: "outpost.tests.\(UUID().uuidString)"))
        #expect(MCPConfirmed.read(account: "a", defaults: defaults) == nil)
        MCPConfirmed.write(Self.steer, account: "a", defaults: defaults)
        #expect(MCPConfirmed.read(account: "a", defaults: defaults) == Self.steer)
        #expect(MCPConfirmed.read(account: "b", defaults: defaults) == nil)
        #expect(MCPConfirmed.read(account: nil, defaults: defaults) == nil)
    }
}
