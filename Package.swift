// swift-tools-version: 6.2
import PackageDescription

// SwiftPM 支持从仓库根目录或 clients/apple 引用同一份清单。
let apple = Context.packageDirectory.hasSuffix("/clients/apple") ? "" : "clients/apple/"

let package = Package(
    name: "LuminyraWeir",
    platforms: [.iOS(.v16), .macCatalyst(.v16), .macOS(.v13)],
    products: [.library(name: "LuminyraWeir", targets: ["LuminyraWeir"])],
    targets: [
        .target(name: "LuminyraWeir", path: apple + "Sources/LuminyraWeir"),
        .testTarget(name: "LuminyraWeirTests", dependencies: ["LuminyraWeir"],
                    path: apple + "Tests/LuminyraWeirTests"),
    ],
    swiftLanguageModes: [.v6]
)
