import SwiftUI
import XCTest
@testable import Outpost

final class PiTests: XCTestCase {
    @MainActor
    func testPiControlsAndSoftwareRow() throws {
        XCTAssertEqual(NewSessionModel.Harness.pi.name, "Pi")
        XCTAssertTrue(PermissionMode.offered(.plan, harness: "pi", permissionModes: [.ask]))
        XCTAssertFalse(PermissionMode.offered(.auto, harness: "pi", permissionModes: [.ask]))
        XCTAssertTrue(PermissionMode.offered(.acceptEdits, harness: "pi", permissionModes: [.ask, .acceptEdits, .auto, .fullAccess]))
        XCTAssertEqual(PreferenceOptions.shownAgent("pi", options: PreferenceOptions.agents(openCodeOn: true, piOn: false)), "lowest-usage")
        XCTAssertEqual(PreferenceOptions.shownAgent("pi", options: PreferenceOptions.agents(openCodeOn: false, piOn: true)), "pi")
        let items = MachinesGallery.software(latest: true)
        let item = try XCTUnwrap(items.first { $0.kind == .pi })
        XCTAssertEqual(item.tool, "pi")
        XCTAssertEqual(item.name, "Pi")
        XCTAssertEqual(item.latest, "0.72.1")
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
            shot.name = scheme == .light ? "pi-ios-light" : "pi-ios-dark"
            shot.lifetime = .keepAlways
            add(shot)
        }
    }
}
