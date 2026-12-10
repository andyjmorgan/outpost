import SwiftUI
import XCTest
@testable import Outpost

final class OpenCodeTests: XCTestCase {
    @MainActor
    func testOpenCodeControlsAndSoftwareRow() throws {
        XCTAssertEqual(NewSessionModel.Harness.opencode.name, "OpenCode")
        XCTAssertTrue(PermissionMode.offered(.plan, harness: "opencode", permissionModes: [.ask]))
        XCTAssertFalse(PermissionMode.offered(.auto, harness: "opencode", permissionModes: [.ask]))
        XCTAssertEqual(PreferenceOptions.shownAgent("opencode", options: PreferenceOptions.agents(openCodeOn: false)), "lowest-usage")
        XCTAssertEqual(PreferenceOptions.shownAgent("opencode", options: PreferenceOptions.agents(openCodeOn: true)), "opencode")
        let items = MachinesGallery.software(latest: true)
        let item = try XCTUnwrap(items.first { $0.kind == .opencode })
        XCTAssertEqual(item.tool, "opencode")
        XCTAssertEqual(item.latest, "1.19.7")
        for scheme in [ColorScheme.light, .dark] {
            let view = ThemedRoot {
                SoftwareList(items: items, busy: nil, canUpdate: true) { _ in }
                    .padding(16)
                    .frame(width: 390)
            }
            .environment(\.colorScheme, scheme)
            let renderer = ImageRenderer(content: view)
            renderer.scale = 2
            let image = try XCTUnwrap(renderer.uiImage)
            XCTAssertGreaterThan(image.size.height, 180)
            let shot = XCTAttachment(image: image)
            shot.name = scheme == .light ? "opencode-ios-light" : "opencode-ios-dark"
            shot.lifetime = .keepAlways
            add(shot)
        }
    }
}
