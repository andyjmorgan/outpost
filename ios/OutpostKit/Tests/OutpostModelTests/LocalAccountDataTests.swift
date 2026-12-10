import Foundation
import Testing
@testable import OutpostModel

struct LocalAccountDataTests {
    @Test func signOutRemovesDraftsNamesFoldersLinksAndDiagrams() throws {
        let defaults = try #require(UserDefaults(suiteName: "outpost.tests.\(UUID().uuidString)"))
        for key in LocalAccountData.keys { defaults.set(["x": "y"], forKey: key) }
        defaults.set("keep", forKey: "outpost.appearance")
        let caches = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        let diagrams = caches.appending(path: "Diagrams")
        try FileManager.default.createDirectory(at: diagrams, withIntermediateDirectories: true)
        try Data("png".utf8).write(to: diagrams.appending(path: "a.png"))
        defer { try? FileManager.default.removeItem(at: caches) }

        LocalAccountData.forget(defaults: defaults, caches: caches)

        for key in LocalAccountData.keys { #expect(defaults.object(forKey: key) == nil) }
        #expect(defaults.string(forKey: "outpost.appearance") == "keep")
        #expect(try FileManager.default.contentsOfDirectory(atPath: diagrams.path).isEmpty)
    }
}
