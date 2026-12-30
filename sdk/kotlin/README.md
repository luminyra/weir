# Weir for Kotlin and Android

Manage the signed-in member’s profile, keys, budgets and usage under `/weir/v1/me`.

## Local integration

This standalone Kotlin/JVM library uses JDK 17 and Kotlin 2.5.0. Add the build in `settings.gradle.kts`, adjusting the path to your checkout.

```kotlin
includeBuild("../weir/sdk/kotlin") { name = "luminyra-weir" }
```

In the application module's `build.gradle.kts`, use the local dependency with Maven Central enabled.

```kotlin
dependencies {
    implementation("dev.luminyra:luminyra-weir:local")
}
```

For Android, OkHttp 5.5.1 requires compile SDK 37 or newer. We tested the following single-module setup with SDK 37.1. If your root project already selects Kotlin 2.5.0, keep that setting. Otherwise, the `apply false` declaration updates the Kotlin compiler used by Android Gradle Plugin 9.5.3 so it can read the SDK's metadata.

```kotlin
plugins {
    id("com.android.application") version "9.5.3"
    kotlin("jvm") version "2.5.0" apply false
}

android {
    compileSdk { version = release(37) { minorApiLevel = 1 } }
    defaultConfig { minSdk = 24 }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}
```

Android apps need `android.permission.INTERNET`. Use the HTTPS endpoint for your deployment. Cleartext is allowed only on loopback. The suspending token provider supplies the current user access token without a Bearer prefix. Never embed service keys in an app.

```kotlin
import dev.luminyra.weir.*

suspend fun example(endpoint: String, token: suspend () -> String?, cursor: String? = null): WeirKeys {
    val client = WeirClient(endpoint, token)
    return client.keys(after = cursor, limit = 20)
}
```

Use `next` as the next `after` cursor until empty. Read `keyOptions()` before creation and display the issued secret only once. Never pass that secret as the session token. Cross-user usage reports belong on a trusted backend.

Coroutine cancellation cancels the underlying HTTP call. Catch `HttpError` for service failures and inspect `status`, `code` and `retryAfter`. Other network failures can throw `IOException`. Avoid logging tokens, response details or request bodies. The SDK disables redirects and automatic connection retries. A request takes at most 30 seconds, plus the wait of a long poll. An `OkHttpClient` with a call timeout of its own keeps it.

## Contract

The [WeirApi](src/main/kotlin/dev/luminyra/weir/WeirApi.kt) and models are generated from the [contract](../../sdk/contract/openapi.json), which a Go test compares with the handlers. After editing it, regenerate from the repository root. One [generator](../typescript/tool/generate.mjs) writes all three clients.

```sh
cd sdk/typescript
npm ci
npm run generate
```

Gradle uses the checked-in sources directly and does not require Node.js.

## Tests

From the Luminyra workspace root run `tug dev run -C weir/sdk/kotlin -- gradle test`. Tests use a simulated transport and require no credentials.

## Pagination and spending

Use `client.visitKeyPages(limit = 20) { page -> ... }` to fetch keys on demand. To finish early, return false from the callback. Cancellation stops iteration and a repeated cursor raises an error.
`spending()` fetches usage and personal budgets concurrently, preserving monetary strings.
Filters apply only to usage. The signed-in identity determines application scope.
Paginated end-user reports require a trusted backend.
