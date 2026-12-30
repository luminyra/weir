# @luminyra/weir

Own profile, API key management, usage and budgets.
Browser ES modules with TypeScript declarations and no runtime dependencies.

## Install from source

With Node 22 or later, run `npm ci`, `npm test` and `npm pack` in
`sdk/typescript`. In your application install the resulting archive.

```sh
npm install /path/to/luminyra-weir-0.1.0.tgz
```

## Usage

```ts
import { WeirClient } from '@luminyra/weir'

const weir = new WeirClient({ baseUrl: '/', accessToken })
const profile = await weir.me()
```

The paths already contain `/weir/v1/me`. Show newly issued keys only to
their owner. Keep them out of logs and storage. Authenticate this client
with a user access token.

Use the service's HTTPS base URL including any gateway prefix. The sample
paths assume a same-origin gateway. HTTP is allowed only on localhost.
Supply the user's short-lived `accessToken` as a string or a callback
returning the latest token, optionally async. Never ship machine credentials.
You can inject `fetch` for testing.

HTTP failures throw `HttpError` with `status`, `code`, `message`, `details`
and `retryAfter`. Pass an optional `AbortSignal` last to cancel a request.
Fetch and abort errors propagate directly. Writes are never retried automatically.
A request takes at most 30 seconds, plus the wait of a long poll. Set `timeoutMs` for
another limit, or 0 for none but your signal.

## Pagination and spending

Use `for await (const page of weir.keyPages({ limit: 20 }, signal))` to fetch keys on demand. To finish early, break. Cancellation stops iteration and a repeated cursor raises an error.
`spending()` fetches usage and personal budgets concurrently, preserving monetary strings.
Filters apply only to usage. The signed-in identity determines application scope.
Paginated end-user reports require a trusted backend.

## Contract

[sdk/contract/openapi.json](../../sdk/contract/openapi.json) describes the user API, and a Go test compares it
with the handlers. `npm run generate` writes the methods and types and the HTTP code of all three
clients from it. Names that differ between the languages are in [sdk/contract/rpc.json](../../sdk/contract/rpc.json).
The [generator](tool/generate.mjs) is the same in every service. Change it in
[luminyra/.github](https://github.com/luminyra/.github/tree/main/sdk) and run `sync.sh` there.
