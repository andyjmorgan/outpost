import Foundation
import Testing
@testable import OutpostTransport

@Test func relayHostDecodesWithAndWithoutDisplayName() throws {
    let json = #"{"hosts":[{"hostId":"a","name":"mac","enrolledAt":"2026-12-01T00:00:00Z","online":true,"hostKey":"00"},{"hostId":"b","name":"pc","displayName":"Desk","enrolledAt":"2026-12-01T00:00:00Z","online":true,"hostKey":"00"}]}"#
    struct List: Decodable { let hosts: [RelayHost] }
    let hosts = try JSONDecoder().decode(List.self, from: Data(json.utf8)).hosts
    #expect(hosts.map(\.online) == [true, true])
    #expect(hosts.map(\.displayName) == [nil, "Desk"])
}
