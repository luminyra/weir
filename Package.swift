// swift-tools-version: 6.2
import PackageDescription

// SwiftPM 支持从仓库根目录或 sdk/swift 引用同一份清单。
let swift = Context.packageDirectory.hasSuffix("/sdk/swift") ? "" : "sdk/swift/"

let package = Package(
    name: "LuminyraWeir",
    platforms: [.iOS(.v16), .macCatalyst(.v16), .macOS(.v13)],
    products: [.library(name: "LuminyraWeir", targets: ["LuminyraWeir"])],
    targets: [
        .target(name: "LuminyraWeir", path: swift + "Sources/LuminyraWeir"),
        .testTarget(name: "LuminyraWeirTests", dependencies: ["LuminyraWeir"],
                    path: swift + "Tests/LuminyraWeirTests"),
    ],
    swiftLanguageModes: [.v6]
)
