// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "KnockieKit",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: [
        .library(name: "KnockieCore", targets: ["KnockieCore"]),
    ],
    targets: [
        .target(name: "KnockieCore"),
        .testTarget(name: "KnockieCoreTests", dependencies: ["KnockieCore"], resources: [.copy("Resources")]),
    ]
)
