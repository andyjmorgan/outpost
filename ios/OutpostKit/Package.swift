// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "OutpostKit",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: [
        .library(name: "OutpostTransport", targets: ["OutpostTransport"]),
        .library(name: "OutpostWire", targets: ["OutpostWire"]),
        .library(name: "OutpostModel", targets: ["OutpostModel"]),
    ],
    targets: [
        .target(name: "OutpostWire"),
        .target(name: "OutpostTransport", dependencies: ["OutpostWire"]),
        .target(name: "OutpostModel", dependencies: ["OutpostTransport"]),
        .testTarget(name: "OutpostTransportTests", dependencies: ["OutpostTransport"]),
        .testTarget(name: "OutpostTransportLiveTests", dependencies: ["OutpostTransport"]),
        .testTarget(name: "OutpostWireTests", dependencies: ["OutpostWire"], resources: [.copy("Fixtures")]),
        .testTarget(name: "OutpostModelTests", dependencies: ["OutpostModel"]),
    ]
)
