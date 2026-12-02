// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "OutpostKit",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: [
        .library(name: "OutpostTransport", targets: ["OutpostTransport"]),
    ],
    targets: [
        .target(name: "OutpostTransport"),
        .testTarget(name: "OutpostTransportTests", dependencies: ["OutpostTransport"]),
        .testTarget(name: "OutpostTransportLiveTests", dependencies: ["OutpostTransport"]),
    ]
)
