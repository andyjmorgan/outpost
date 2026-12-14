import SwiftUI
import XCTest
@testable import Outpost

final class ActivityCardsTests: XCTestCase {
    @MainActor
    func testCardsInBothThemes() throws {
        for scheme in [ColorScheme.light, .dark] {
            let view = ThemedRoot {
                ActivityCards {
                    ForEach(ActivityCardsGallery.cases, id: \.label) { item in
                        ActivityCardView(row: item.row, now: .now, flagged: item.flagged, pinned: item.pinned) {}
                    }
                }
                .padding(24)
                .frame(width: 960)
            }
            .environment(\.colorScheme, scheme)
            let renderer = ImageRenderer(content: view)
            renderer.scale = 2
            let image = try XCTUnwrap(renderer.uiImage)
            XCTAssertGreaterThan(image.size.height, 112 * 6)
            let name = scheme == .light ? "activity-cards-light" : "activity-cards-dark"
            if let dir = ProcessInfo.processInfo.environment["SHOTS"], let png = image.pngData() {
                try png.write(to: URL(fileURLWithPath: dir).appendingPathComponent(name + ".png"))
            }
            let shot = XCTAttachment(image: image)
            shot.name = name
            shot.lifetime = .keepAlways
            add(shot)
        }
    }
}
