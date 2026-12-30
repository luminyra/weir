# LuminyraWeir

Swift 6.2 用户端 SDK，支持 iOS 16、Mac Catalyst 16 和 macOS 13 起的系统。提供个人资料、API 密钥、用量和预算能力，运行时仅依赖系统框架。

## Swift Package Manager

在应用的 `Package.swift` 中引用相邻仓库，再把产品加入应用目标的依赖列表。

```swift
// Package.dependencies
.package(path: "../weir")

// Target.dependencies
.product(name: "LuminyraWeir", package: "weir")
```

远程集成使用仓库根地址 `https://github.com/luminyra/weir.git`，选择已包含此客户端的提交或标签。

## 使用

```swift
import Foundation
import LuminyraWeir

func example(baseURL: URL, token: @escaping Weir.AccessToken) async throws {
    let client = try WeirClient(baseURL: baseURL, accessToken: token)
    let result = try await client.keys(.init(limit: 20))
    // 在应用中使用 result
    _ = result
}
```

客户端自动添加 `/weir/v1/me`，网关地址不要重复包含这段路径。`keys` 支持 `after` 和 `limit`。`createKey` 返回的密钥只展示给所属用户一次，避免写入日志、缓存或 SDK 的用户令牌回调。

`baseURL` 使用可信 HTTPS 地址，允许路径前缀，只有回环地址允许 HTTP。`accessToken` 在需要认证时读取当前用户的原始访问令牌，不含 `Bearer ` 前缀。不要在应用中嵌入服务密钥。默认传输使用 `URLSession` 并拒绝重定向。测试可注入 `transport`，自定义传输也需拒绝重定向。请求超过 30 秒没有收到数据会超时，长轮询另加等待时间。

`Weir.ClientError` 表示客户端校验或响应格式错误。`Weir.HTTPError` 提供 `status`、`code`、`message`、原始 `details` 和 `retryAfter`。网络错误、取消和解码错误原样抛出。请避免记录完整响应内容。

所有方法见 [API.swift](Sources/LuminyraWeir/API.swift)。

方法和类型由 [契约](../../sdk/contract/openapi.json) 生成，Go 测试会比对契约与服务端接口。三端共用[同一个生成器](../typescript/tool/generate.mjs)。修改契约后，使用 Node.js 在仓库根目录执行以下操作，应用构建无须 Node.js。

```sh
cd sdk/typescript
npm ci
npm run generate
```

在 Luminyra 工作区中，从本仓库根目录通过 `tug dev run -only weir -- swift test -j 2` 验证，远端需已配置 Swift 6.2。测试使用模拟传输，不访问真实用户数据。

## 分页与用量

`try await client.visitKeyPages(.init(limit: 20)) { page in ... }` 按需读取密钥，回调返回 false 可提前结束。重复游标会报错，取消任务会停止读取。`try await client.spending()` 并发读取用量和个人预算，保留金额字符串。过滤条件只作用于用量，应用范围由当前身份决定。按终端用户分页的报表由可信后端读取。
