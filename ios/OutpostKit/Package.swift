// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "OutpostKit",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: [
        .library(name: "OutpostTransport", targets: ["OutpostTransport"]),
        .library(name: "OutpostWire", targets: ["OutpostWire"]),
    ],
    targets: [
        .target(name: "OutpostWire"),
        .target(name: "OutpostTransport", dependencies: ["OutpostWire"]),
        .testTarget(name: "OutpostTransportTests", dependencies: ["OutpostTransport"]),
        .testTarget(name: "OutpostTransportLiveTests", dependencies: ["OutpostTransport"]),
        .testTarget(name: "OutpostWireTests", dependencies: ["OutpostWire"], resources: [.copy("Fixtures")]),
    ]
)
