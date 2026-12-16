import SwiftUI
import UIKit
import XCTest
@testable import Outpost

final class NamedSchedulesTests: XCTestCase {
    @MainActor
    func testNativeScheduleScreensInBothThemes() async throws {
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let backend = NamedSchedulesBackend.gallery
        let rows = try await backend.list("gallery", "briefing")
        for scheme in [ColorScheme.light, .dark] {
            for editing in [false, true] {
                let root = ThemedRoot {
                    NavigationStack {
                        if editing {
                            NamedScheduleForm(backend: backend, host: "gallery", session: "briefing", saved: rows[0], enabled: true, compact: true) {}
                        } else {
                            Form { NamedSchedulesSection(backend: backend, host: "gallery", session: "briefing", enabled: true, compact: true) }
                                .navigationTitle("Triggers")
                        }
                    }
                }.environment(\.colorScheme, scheme)
                let controller = UIHostingController(rootView: root)
                let window = UIWindow(windowScene: scene)
                window.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
                window.overrideUserInterfaceStyle = scheme == .light ? .light : .dark
                window.rootViewController = controller
                window.makeKeyAndVisible()
                defer { window.isHidden = true }
                controller.view.setNeedsLayout()
                controller.view.layoutIfNeeded()
                // Allow the gallery's asynchronous list read and native Form layout to finish.
                try await Task.sleep(for: .milliseconds(500))
                controller.view.layoutIfNeeded()
                let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                    XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true), "Native controls must render before capturing")
                }
                let pixels = try XCTUnwrap(image.cgImage?.dataProvider?.data) as Data
                XCTAssertGreaterThan(Set(pixels).count, 16, "Reject blank screenshots")
                XCTAssertEqual(image.size.width, 390)
                XCTAssertEqual(image.size.height, 844)
                let shot = XCTAttachment(image: image)
                shot.name = "named-schedules-\(editing ? "edit" : "list")-\(scheme == .light ? "light" : "dark")"
                shot.lifetime = .keepAlways
                add(shot)
            }
        }
    }
}
