<img align="right" src="https://images.luminyra.dev/luminyra/github/weir/logo-v5.webp" alt="A wooden spillway directing a stream through one channel." width="96" height="96">

# weir

A model gateway for a team, assembled from the [Luminyra](https://github.com/luminyra) libraries. One binary and a PostgreSQL database give you:

- one endpoint with application-scoped keys for the OpenAI Chat Completions, OpenAI Responses, Anthropic Messages and Gemini APIs, so that Claude Code, Codex, SDKs and editors all point at the same place, plus OpenAI embeddings, Cohere-style rerank and OpenAI's speech-to-text and text-to-speech APIs;
- routes: a model name that clients ask for, served by one or more provider models or other routes, with priority, weighted, fastest-first or quota-aware choice, sessions kept on a warm prompt cache, and failover before the first byte;
- translation between the four APIs when a route's provider speaks another one ([loom](https://github.com/luminyra/loom));
- rewrite rules on routes and providers that set, default, cap or remove members of the upstream request and its headers, and prompt cache breakpoints marked on Anthropic requests that have none;
- providers from built-in presets (Anthropic, OpenAI, Gemini, DeepSeek, Moonshot, Zhipu, Bailian, MiniMax, Volcengine, SiliconFlow, OpenRouter, xAI, Mistral, Groq, Ollama, Voyage AI, Jina AI, Cohere), the cloud platforms (Claude and Gemini on Vertex AI, Claude on Amazon Bedrock, Azure OpenAI) or any OpenAI- or Anthropic-compatible endpoint, each with a pool of credentials sealed in the database;
- cooldowns from the providers' rate limit headers per credential, outlier ejection, and credentials turned off when a provider refuses them;
- balances and plan allowance windows read from the vendors' usage endpoints, or any relay's through JSON paths, so that a spent credential rests until its window renews and low balances alert;
- spending limits per application, key, member and project, by day, week, month or a rolling window, reserved before a request and settled at its real cost ([toll](https://github.com/luminyra/toll)), and requests and tokens per minute per key;
- a usage log of every request with tokens, cost and latency, and Prometheus metrics;
- an admin HTTP/JSON API, a command line and a [web console](#web-console), with weir's own members and admin keys or with [ward](https://github.com/luminyra/ward) signing members in.

Use `weir serve` for your team's API keys and enterprise endpoints. [Personal mode](#personal-mode) runs separately on loopback for your own Codex or Claude Code subscription and trusted OpenCode providers.

<p align="center"><img src="https://images.luminyra.dev/luminyra/github/weir/cover-v4.webp" alt="Water spills over a stone weir as a red leaf floats downstream." width="640"></p>

## Status

Local and cloud standalone gateways use PostgreSQL. One schema represents one workspace. See [personal pool migration](#import-a-personal-pool) and [application grants](#applications-and-model-grants) for setup instructions.

Released as v0.x: the schema, the configuration and the admin API may still change between minor versions; the [CHANGELOG](CHANGELOG.md) lists each change. Build it from a checkout:

```sh
make build        # bin/weir
```

## Personal mode

Use the CLI accounts on this machine with a private PostgreSQL database or schema, Node.js 22+ and the official CLI for each subscription. Keep a separate schema for each owner and for `weir serve`. Personal mode holds one PostgreSQL session for the executor lock and requires at least two connections. Stop a running executor before switching ports. If the lock session disconnects, the executor stops accepting requests and must be restarted.

For an existing installation, [preview the legacy pool](#import-a-personal-pool) before the first start. For a fresh database you can run the following commands.

```sh
createdb weir_personal
export WEIR_DATABASE_URL="postgres:///weir_personal"
bin/weir auth status codex
bin/weir auth status claude
# Only if needed, sign in with the corresponding subscription.
# bin/weir auth login codex
# bin/weir auth login claude
bin/weir personal
```

In another terminal, use the key in `~/.weir/personal.key` (created on first start, mode 0600). Keep it private. Anyone with the key and local access can spend your allowance. Back up the file securely. PostgreSQL stores its hash and checks ownership at every restart. Deleting it will prevent access to the workspace. Issue separate application keys for regular use and revoke them individually. Keep the service on loopback and use only accounts you are authorized to use personally.

```sh
export WEIR_PERSONAL_KEY="$(cat ~/.weir/personal.key)"
curl http://127.0.0.1:8787/v1/chat/completions \
  -H "Authorization: Bearer $WEIR_PERSONAL_KEY" -H "Content-Type: application/json" \
  -d '{"model":"codex","messages":[{"role":"user","content":"Hello"}]}'
curl http://127.0.0.1:8787/v1/messages \
  -H "x-api-key: $WEIR_PERSONAL_KEY" -H "Content-Type: application/json" \
  -d '{"model":"claude","max_tokens":128,"stream":true,"messages":[{"role":"user","content":"Hello"}]}'
```

Local health checks can use `GET /livez` and `GET /readyz` without a key. These [srv](https://github.com/luminyra/srv) probes report process health and lifecycle readiness. Check `/v1/quotas` separately for account availability.

The same aliases work with Responses and Gemini generateContent. `GET /v1/models` lists configured aliases, including ones whose CLI still needs login. The defaults are `codex=codex/default` (the CLI default) and `claude=claude/sonnet`. The first start can seed a custom list with repeated `-model alias=provider/model` flags. Thereafter use `weir auth models` to inspect the saved list and `weir auth models fast=claude/haiku code=codex/default` to replace it live. Use `-port 8788` before the model list for another listener. A newly added provider starts empty. Remove all its accounts before dropping its last alias.

Each request starts a fresh CLI in a temporary directory. The CLI owns login and refresh. Weir sends the text history as a prompt, so CLI instructions, latency and token use differ from native model APIs. Claude streams text deltas. Codex emits completed messages. For client function tools, Weir buffers a structured decision and returns the calls to your client. Validate arguments and permissions there before executing them. Send the tool results with the next turn. This mode supports one text completion per request. It does not implement media input, server-side conversation state or custom response schemas. CLI generation can ignore sampling settings, stop sequences and requested token limits. One generation runs per account at a time, with a ten-minute timeout including queue time.

### Optional local Quay listener

To give local tools a port that routes only model calls and discovery, run [Quay](https://github.com/luminyra/quay) on the same machine as `weir personal`. From the Weir root, start Quay in a second terminal.

```sh
quay check -config examples/personal/quay.toml
quay -config examples/personal/quay.toml
```

Use `http://127.0.0.1:8789/v1` and the personal key. The [configuration](examples/personal/quay.toml) passes the original bearer token or `x-api-key` to Weir. Quay delegates authentication to Weir with `auth.public`. It allows `GET /v1/models` and POST requests for Chat Completions, Responses and Messages, with up to four in-flight requests per generation route. Weir still serializes generations per account.

Keep both services on loopback. Use port 8787 directly for account changes, quotas, probes and Gemini. Local processes can still reach that port, so keep the control key private. Changes made with `weir auth add` or `remove` take effect through Quay without restarting either service.

### Subscription quotas and account pools

`bin/weir auth usage` reads the default Codex and Claude accounts directly. Supply specific references to check other accounts. The CLI shows used and remaining percentages and the local reset time. Codex reports windows through its app server's `account/rateLimits/read`. Claude Code reports them through the local `/usage` command. Claude's reader expects English output and requests UTC. A CLI version that cannot report a window may show an unknown reset or a read error.

```sh
# Sign in to a second account in an isolated CLI configuration directory.
bin/weir auth login codex:work
bin/weir auth status codex:work
bin/weir auth list
bin/weir auth usage codex:default codex:work claude:default

# With weir personal already running, mount the new account alongside the default.
bin/weir auth add codex:work
bin/weir auth mounted
bin/weir auth remove codex:work
```

`default` uses your existing CLI session. Other profile names use lowercase letters, digits, underscores and hyphens and start with a letter or digit. Each has a private directory under `~/.weir/accounts/<provider>/<profile>`, selected with `CODEX_HOME` or `CLAUDE_CONFIG_DIR`. `auth list` lists local profiles including the two default slots. It does not verify login. Use `auth mounted` to see which accounts the running gateway can route to.

Log in once, then use `auth add provider:profile` and `auth remove provider:profile` to change the pool without restarting. For a gateway on another port, append `-port 8788` to any of these three management commands. Each command prints the current membership. Repeating an add or removal is safe. A removal preserves the login and lets requests already in progress finish. Removing the last account for a provider hides its models until you add an account.

PostgreSQL stores ordered membership, empty pools, the last successful quota readings and model aliases. Changes commit with an audit entry and a revision. The control response includes `X-Weir-Revision`. Subscription sessions remain with the CLI or local integration. An unavailable named CLI profile stays unmounted until you sign in and run `weir auth add`. Changing the listener port preserves all selections.

### Import a personal pool

Choose one legacy file and supply the original `-model` flags for custom aliases. A preview may apply schema migrations. It leaves membership, keys and usage unchanged. Review `needs_login` and the full proposed list, including defaults for providers absent from the file.

```sh
bin/weir personal -preview -import-pool "$HOME/.weir/pool-8787.json"
bin/weir personal -import-pool "$HOME/.weir/pool-8787.json"
# Subsequent starts
bin/weir personal
```

An identical import is safe to repeat. Conflicting selections are rejected. Keep the original file as a backup. Ordinary starts never read or write a pool file.

### Personal controls

The CLI uses a separate local key in `~/.weir/control-<port>.key`, generated on startup and removed on clean shutdown. Keep this key private. The model API key does not grant access to `GET /personal/accounts`, `PUT` and `DELETE /personal/accounts/{provider:profile}`, `GET` and `PUT /personal/models`, or `GET` and `POST /personal/quotas`, which answers like `/v1/quotas` below.

On start, `weir personal` prints a [console](#web-console) link, `http://127.0.0.1:8787/console/#key=...`, carrying the control key in the URL fragment, which the browser never sends; the console takes it and removes it from the address bar. The console mounts and unmounts accounts, reads their allowances, edits the model aliases, and shows usage, keys, applications and the audit log. The key changes at every start, so open the new link after a restart.

On a fresh workspace you can seed a pool with `bin/weir personal -account codex:default -account codex:work`. Specifying accounts for a provider replaces its default list, so include `:default` explicitly to keep it. When several subscriptions serve an alias, send `X-Weir-Account: codex:work` to pin the call to one account, or `X-Weir-Account: pool` to allow quota-aware routing and failover for this request. Omitting the header then returns 400. A single eligible profile needs no header. Do not mix accounts with different data access requirements in a pool.

The gateway reads quotas at startup and then on five-minute boundaries by default. Each refresh checks up to four accounts at a time with [conc](https://github.com/luminyra/conc). [tick](https://github.com/luminyra/tick) skips overlapping runs. Use `-quota-refresh 10m` to change the interval, or `-quota-refresh 0` for manual refresh only. The personal key authenticates both endpoints.

```sh
curl -H "Authorization: Bearer $WEIR_PERSONAL_KEY" http://127.0.0.1:8787/v1/quotas
curl -X POST -H "Authorization: Bearer $WEIR_PERSONAL_KEY" http://127.0.0.1:8787/v1/quotas
```

GET shows the last readings. POST refreshes the mounted accounts and returns their readings. A window has `used`, `remaining` and `limit` in percent, and `resets_at` when known. `error` marks a failed read and any retained windows are stale. The quota strategy skips spent accounts, prefers earlier renewals below 90% usage, and deprioritizes accounts at or above 90%. A model-specific window applies only to matching models. Unknown quotas remain eligible. A failed read preserves a known exhausted window until its reset. A 429 cools that account for the affected model. Only a request opting into pool routing can fail over to another identity. If every account is resting with a known reset, the gateway returns 429 with `Retry-After`.

### OpenCode provider plugins

Load a **trusted local JavaScript module** with its dependencies installed. It runs with your OS permissions. Only the operator chooses the module path at startup. Use the OpenCode 1.x entry point (often `opencode.mjs`), and substitute the plugin's actual `auth.provider` and model IDs below.

```sh
bin/weir auth login ./my-plugin/opencode.mjs 0
bin/weir auth status ./my-plugin/opencode.mjs
bin/weir personal -plugin ./my-plugin/opencode.mjs \
  -model demo=example/model-id -model codex=codex/default -model claude=claude/sonnet
```

The worker loads a default or named async plugin factory. It supports `config`, `auth.methods` (OAuth auto or code callback, API key from a pipe), `auth.loader(getAuth, provider)`, loader `fetch` and `client.auth.set`. An optional `auth.refresh` runs before expiry. Login method numbers start at zero. Plugin credentials are local JSON files under `~/.weir/plugins` with mode 0600. A private workspace permits one active executor. For multiple plugin accounts, sign in with `bin/weir auth login ./my-plugin/opencode.mjs:work`, then select `-account example:default -account example:work` alongside the plugin and model flags. The optional `auth.usage(getAuth, provider)` extension returns `windows` with a name, percentage used in `used`, optional `resetsAt` (ISO or Unix time) and `span` in seconds. Plugins without this hook report `unsupported` and can still fail over on rate limits.

Set the provider's `npm` to `@ai-sdk/openai` for Responses, `@ai-sdk/anthropic` for Messages or `@ai-sdk/google` for Gemini. Other providers use Chat Completions. The loader's `baseURL` takes precedence over `options.baseURL` and `api`. Supply a base including the version for OpenAI or Gemini and the root for Anthropic. This host implements a subset of the provider API. It does not run OpenCode 2.x setup plugins, Bun-only code, UI extensions or arbitrary OpenCode server hooks.

## Quickstart

<p align="center"><a href="https://images.luminyra.dev/luminyra/github/weir/demo-v4.webp"><img src="https://images.luminyra.dev/luminyra/github/weir/demo-v4.webp" alt="The gateway reserves $0.05 before the call, charges $0.03 for usage and releases the remaining $0.02." width="760"></a></p>

The example starts a fresh PostgreSQL 18.7 database. To keep an existing database, use its connection URL and skip the Docker command. To upgrade an older major version, use `pg_upgrade` or restore a logical backup into a new database. Keep the original volume until you have verified the upgrade.

```sh
# a database
docker run -d --name weir-pg -e POSTGRES_PASSWORD=weir -e POSTGRES_USER=weir -e POSTGRES_DB=weir -p 127.0.0.1:5432:5432 postgres:18.7@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328

export WEIR_DATABASE_URL='postgres://weir:weir@127.0.0.1:5432/weir?sslmode=disable'
export WEIR_SECRETS_KEY=$(bin/weir keygen)     # keep it: it opens the provider credentials

bin/weir migrate
bin/weir admin bootstrap -name ops             # prints the first admin key, once
bin/weir serve                                 # 127.0.0.1:8080, probes and metrics on 127.0.0.1:9902
```

In another terminal, with the admin key:

```sh
export WEIR_KEY=weir_...                       # the bootstrap key
export WEIR_SERVER=http://127.0.0.1:8080

bin/weir admin providers create name=anthropic preset=anthropic credential="$ANTHROPIC_API_KEY"
bin/weir admin providers test anthropic -model claude-sonnet-4-5
bin/weir admin routes create -data '{"name":"sonnet","targets":[{"provider":"anthropic","model":"claude-sonnet-4-5"}]}'

bin/weir admin members create name=alice
bin/weir admin keys create member=alice name=laptop     # the key is shown once
bin/weir admin budgets set member:alice month=200 5h=20

curl $WEIR_SERVER/v1/chat/completions -H "Authorization: Bearer $WEIR_KEY" \
  -d '{"model":"sonnet","messages":[{"role":"user","content":"Hello"}]}'
```

Point a coding tool at weir with a member's key:

```sh
WEIR_KEY=weir_... bin/weir connect claude-code   # edits ~/.claude/settings.json
bin/weir connect codex                           # edits ~/.codex/config.toml; export WEIR_API_KEY
bin/weir connect claude-code -undo               # puts back what it changed
```

`connect` changes only the members it manages and keeps the rest of the file byte for byte.

## Commands

| Command | Does |
| --- | --- |
| `weir personal [-port 8787] [-plugin FILE] [-model alias=provider/model]` | serves your local subscriptions and plugins |
| `weir auth mounted`, `weir auth add provider:profile`, `weir auth remove provider:profile` | show or change the running personal gateway’s account pools |
| `weir auth list` and `weir auth usage [REF ...]` | list local profiles and query subscription allowances |
| `weir auth login` or `weir auth status` followed by `codex`, `claude` or a plugin file | delegates to the CLI or plugin |
| `weir serve -config weir.toml` | serves; `serve` is the default command |
| `weir migrate` | applies the database schema, weir's and the budget tables; `serve` does it too unless `migrate = false` |
| `weir keygen` | prints a new key for `secrets.key` |
| `weir admin bootstrap [-name ops] [-email ...]` | creates the first admin member and an admin key, straight in the database; refuses when an admin exists |
| `weir admin <resource> <command>` | manages weir over the admin API; `weir admin help` lists the resources |
| `weir usage [-by model] [-from 2026-12-01] [-session ID] [-all]` | shows spending: your own, or everyone's with an admin key; `-by session` totals each client session, `-session` keeps one; audio tokens, seconds and characters appear when any group has speech |
| `weir me [keys [create [data] \| revoke ID] \| budgets]` | shows who you are, your keys and budgets; with a ward token, makes and revokes your own keys |
| `weir connect claude-code\|codex [-undo]` | points a coding tool at weir |
| `weir version` | prints the version |

`weir admin` lists come in pages: `-limit` sets the page size, `-after` continues from the cursor a page printed, and `-all` fetches every page. `-o table|json` picks the output of `weir admin` and `weir usage`: tables on a terminal, JSON otherwise.

Commands that call the API read `WEIR_SERVER` (default `http://localhost:8080`) and `WEIR_KEY`, or `-server` and `-key`. When ward signs members in, `WEIR_TOKEN` or `-token` passes a ward access token instead of a key. Bodies are `-data JSON`, `-f file` (`-` for standard input) or `field=value` pairs whose values are parsed as JSON when they can be, so `rpm=60` is a number and `allowed=["claude-*"]` a list.

## Web console

`weir serve` serves a web console at `/console/` on the listen address; `console.disabled = true` turns it off. Sign in with a weir key or, when ward signs members in, a ward access token. An admin key manages the whole gateway: an overview of the last 30 days, usage by any dimension with the recent requests, providers and their credential pools, quotas and test requests, routes with their live status, model prices, members, keys, applications, projects, budgets, alert endpoints and the audit log. Any other key sees its own keys, budgets and usage. The token stays in the tab's session storage unless you ask the console to remember it on that device.

The console is a single-page application in `internal/port/console/web`, built into `internal/port/console/dist` beside it and embedded in the binary, so weir still ships as one file and needs no Node.js to run. It holds no authority of its own: it calls the [admin API](#admin-api) with the key you give it, and settings without a form of their own, such as rewrite rules, quota sources and price tiers, are edited as JSON. It is served with a strict Content Security Policy, no framing and no referrer. It is in English and Chinese, and follows the system's light or dark scheme unless you pick one.

## Configuration

The file holds how weir runs; members, keys, providers, routes, model prices and budgets live in the database. `-config` or `WEIR_CONFIG` names the file, and every key can also be set by a `WEIR_` variable: `WEIR_DATABASE_URL`, `WEIR_SECRETS_KEY`, `WEIR_GATEWAY_MAX_ATTEMPTS` and so on. `weir serve -h` lists them. The file is [TOML](https://toml.io) and unknown keys are errors. Durations are strings such as `"500ms"`, `"10s"` or `"5m"`, and prices are decimal strings such as `"3"` or `"0.075"`. [examples/weir.toml](examples/weir.toml) is a starting point.

| Key | Default | Meaning |
| --- | --- | --- |
| `listen` | `:8080` | the model APIs, the admin API and the web console |
| `console.disabled` | `false` | serve no [web console](#web-console) at `/console/` |
| `internal.address` | `127.0.0.1:9902` | `/livez`, `/readyz` and `/metrics`; `internal.disabled` turns it off |
| `database.url` | required | PostgreSQL connection URL; `database.password` adds the password to it; pool sizes as in cask |
| `migrate` | `true` | apply the schema at startup |
| `secrets.key` / `secrets.key_file` | required | base64 32-byte key that seals provider credentials and alert webhooks (AES-256-GCM) |
| `secrets.key_id` | `1` | the current key's ID, written into each sealed value |
| `secrets.previous` | | older keys by ID; values they sealed open and are sealed again with the current key at startup |
| `gateway.max_attempts` | `3` | most targets one request tries |
| `gateway.default_max_tokens` | `8192` | output limit for an upstream that requires one when the request sets none and the model's output limit is unknown, and for budget estimates |
| `gateway.max_output_tokens` | `32768` | the most output tokens weir asks for on a request's behalf, from the model's known output limit, when the request sets none and the upstream requires a limit |
| `gateway.stream_idle_timeout` | `3m` | maximum idle interval between upstream body reads for both streaming and non-streaming calls, and deadline per downstream stream write or flush |
| `gateway.default_rpm` | `0` | requests per minute per key when the key sets none; `0` is no limit |
| `gateway.default_tpm` | `0` | tokens per minute per key when the key sets none; `0` is no limit (see [Rate limits](#rate-limits)) |
| `gateway.auto_cache` | `true` | mark prompt cache breakpoints on Anthropic requests that have none (see [Prompt cache breakpoints](#prompt-cache-breakpoints)) |
| `gateway.overload_cooldown` | `10s` | how long a target that answered 503 or 529 is skipped |
| `gateway.rate_limit_cooldown` | `30s` | how long a rate-limited target is skipped when the provider does not say |
| `gateway.max_cooldown` | `10m` | the longest cooldown |
| `gateway.allow_direct` | `false` | let every key call `provider/model` directly; admin keys always may |
| `gateway.key_cache_ttl` | `30s` | secret lookup cache lifetime including misses. PostgreSQL admission checks current key and member access on every request. NOTIFY refreshes only the local lookup cache |
| `gateway.cache_ttl` | `5m` | how long an `auto` sticky route keeps a session on the target and credential that last served it (see [Sticky sessions](#sticky-sessions)) |
| `gateway.max_sessions` | `100000` | most sessions of `auto` sticky routes each instance remembers |
| `gateway.share_sessions` | `false` | share the sessions of `auto` sticky routes through PostgreSQL |
| `gateway.max_body_bytes` | `32 MiB` | largest request body |
| `gateway.dial_timeout`, `response_header_timeout`, `max_idle_conns_per_host` | `10s`, `10m`, `64` | upstream connections |
| `budgets.time_zone` | `UTC` | zone of daily, weekly and monthly windows |
| `budgets.hold_ttl` | `30m` | how long an unfinished request holds budget |
| `budgets.disabled` | `false` | enforce no budgets |
| `usage.buffer`, `batch`, `interval` | `10000`, `500`, `1s` | the asynchronous usage writer |
| `usage.partitions_ahead` | `2` | monthly usage partitions created in advance |
| `usage.retention` | `0` | how long usage records are kept, such as `2160h`; a monthly partition is dropped once all of it is older; `0` keeps them |
| `pricing.catalog_file` | | JSON array of toll catalog entries; reloads |
| `pricing.litellm_file` | | a copy of LiteLLM's `model_prices_and_context_window.json`, the last fallback; reloads |
| `pricing.fallback` | | a price, `rates` in dollars per million by meter, for models no source prices; reloads |
| `alerts.thresholds` | `[80, 100]` | percentages of a budget limit that alert, once per window |
| `alerts.key_expiry_warning` | `168h` | how long before a key expires it alerts; `0` never |
| `alerts.quota_threshold` | `90` | percentage of a provider's allowance window whose use alerts, once per window and renewal; `0` never |
| `alerts.allow_private_networks` | `false` | let alert webhooks reach private, loopback and link-local addresses |
| `alerts.endpoints` | | webhooks besides those the admin API manages: `name`, `url`, `format`, `secret`, `events` |
| `alerts.disabled` | `false` | send no alerts |
| `probe.interval` | `30s` | how often the prober looks for providers and targets to test |
| `probe.min_backoff`, `probe.max_backoff` | `1m`, `30m` | the wait before the first probe, doubling after each failure up to the maximum |
| `probe.timeout` | `30s` | time one probe may take |
| `probe.disabled` | `false` | probe nothing; turn providers on by hand |
| `catalog.interval` | `24h` | how often the model catalogs are synced, by one instance |
| `catalog.models_dev_url`, `catalog.litellm_url` | models.dev's `api.json`, LiteLLM's price list on GitHub | where the catalogs come from; empty skips one |
| `catalog.timeout`, `catalog.max_bytes` | `1m`, `64 MiB` | limits of one fetch |
| `catalog.alert` | `false` | send `catalog.changed` alerts |
| `catalog.disabled` | `false` | sync only on demand |
| `quota.interval` | `1m` | how often the instance holding the quota lease looks for credentials to read |
| `quota.refresh` | `10m` | how often a credential is read when its quota sets no `interval` |
| `quota.timeout` | `30s` | time one read may take |
| `quota.disabled` | `false` | read quotas only with `weir admin providers quota NAME refresh` |
| `ward.issuer` | | ward's issuer URL; set, ward signs weir's members in (see [Members and ward](#members-and-ward)); empty runs weir standalone |
| `ward.apps` | | the ward apps whose access tokens weir takes, the `aud` of the tokens |
| `ward.admin_roles` | `[weir.admin]` | ward app roles that make a user a weir admin |
| `ward.member_roles` | | ward app roles a user needs at all; empty lets every user of `ward.apps` in as a member |
| `ward.jwks_url` | `<issuer>/.well-known/jwks.json` | where ward's keys are read, such as ward's address inside the cluster when its public URL is not reachable from weir; a plain `http` URL whose host is not a loopback address needs `ward.jwks.allow_http` |
| `ward.jwks`, `ward.leeway` | as in seal, `30s` | the cache of ward's keys (`ttl`, `min_refresh`, `max_stale`, `allow_http`), and the clock skew allowed |
| `ward.address`, `ward.secret_keys`, `ward.insecure` | | ward's gRPC address (`host:port`, or `disc:///ward` with `discovery`) and the `sk_` secret keys by app ID, with which weir checks the ward apps that applications link to; `insecure` calls ward without TLS. The calls carry the trace, have a 5s deadline, retry idempotent methods and stop for a while when ward keeps failing |
| `discovery.enabled`, `.address`, `.consul`, `.name` | off, none, `http://127.0.0.1:8500`, `weir` | register `address`, the `listen` address as quay and other services reach it, in Consul while weir is ready, and resolve `disc:///` addresses there (see [disc](https://github.com/luminyra/disc)) |
| `identity.enabled`, `.cert_file`, `.key_file`, `.ca_file`, `.trust_domain`, `.client_certs`, `.callers`, `.tokens` | off, , , , `luminyra.internal`, `require`, all | weir's identity among the platform's services ([seal/workload](https://github.com/luminyra/seal/tree/main/workload)): the listener serves mutual TLS as `spiffe://<trust_domain>/weir`, with HTTP/2 by ALPN, admits the `callers` services, such as `quay`, and learns the caller from its certificate or a service token; weir calls ward, and reads ward's keys, with its certificate, adding a service token with `tokens.client_secret`. `client_certs = "optional"` also serves clients without a certificate |
| `ward.webhook.path`, `ward.webhook.secrets`, `ward.webhook.app_secrets` | `/hooks/ward` | where ward posts its user events on the public listener, and their `whsec_` secrets, for every app or by app ID; no secret turns the webhook off |
| `ward.events.url`, `creds_file`, `stream`, `subject_prefix`, `group` | , , `WARD_EVENTS`, `ward.events`, `weir` | the NATS JetStream that ward publishes its user events to; empty `url` reads none |
| `access_log` | `true` | log every request, masking query parameters named `key` on both model and administration APIs |
| `log.level`, `log.format` | `info`, `json` | the lowest level logged, `debug`, `info`, `warn` or `error`, and `json` or `text` |
| `telemetry.otlp_endpoint`, `otlp_insecure` | | an OTLP/gRPC collector to export traces and metrics to, and whether to send without TLS (see [Observability](#observability)) |
| `telemetry.trace_sample_ratio`, `metric_interval` | `1`, `30s` | the share of new traces recorded, and how often metrics are exported |
| `lifecycle` | | start and shutdown timeouts, as in srv |
| `reload_interval` | `1m` | how often the database configuration is read again in case a notification was missed |

Sections other than `pricing` take effect at the next start.

## Model APIs

| Path | API |
| --- | --- |
| `POST /v1/chat/completions` | OpenAI Chat Completions |
| `POST /v1/responses` | OpenAI Responses |
| `POST /v1/messages` | Anthropic Messages |
| `POST /v1/messages/count_tokens` | Anthropic token counting |
| `POST /v1/responses/input_tokens` | OpenAI Responses token counting |
| `POST /v1beta/models/{model}:generateContent`, `:streamGenerateContent`, `:countTokens` | Gemini |
| `POST /v1/embeddings` | OpenAI embeddings, for `embedding` routes |
| `POST /v1/rerank` | rerank in the body Cohere, Jina, Voyage and SiliconFlow share, for `rerank` routes |
| `POST /v1/audio/transcriptions`, `POST /v1/audio/translations` | OpenAI speech-to-text, a multipart upload, for `transcription` routes |
| `POST /v1/audio/speech` | OpenAI text-to-speech, for `speech` routes |
| `GET /v1/models`, `GET /v1beta/models` | the chat routes the key may use, in OpenAI, Anthropic (with `Anthropic-Version`) or Gemini form |

A key goes in `Authorization: Bearer`, `x-api-key`, `x-goog-api-key` or `?key=`, so each SDK works unchanged. Errors, weir's own included, come in the API the client called.

The `model` a client sends names a route, or `provider/model` for direct access. A key's `allowed` list (patterns such as `claude-*`) limits the routes it may use.

When the client's API and the provider's match, the body passes through with only the model replaced, and the response and stream name the route the client asked for; otherwise loom translates the request, the response and the stream. A Responses request that continues a stored response (`previous_response_id`) needs a provider that speaks the Responses API.

### Embeddings and rerank

A route has a `kind`: `chat` (the default), `embedding` or `rerank`. Chat routes serve the generation and token counting APIs and are listed by `/v1/models`; an `embedding` route serves only `/v1/embeddings` and a `rerank` route only `/v1/rerank`. Asking an API for a route of another kind is a 404, in the OpenAI error shape like every error of these two APIs. A direct `provider/model` takes the kind of the API called.

```sh
weir admin routes create -data '{"name":"embed","kind":"embedding","targets":[{"provider":"openai","model":"text-embedding-3-small"},{"provider":"voyage","model":"voyage-3.5"}]}'
weir admin routes create -data '{"name":"rerank","kind":"rerank","targets":[{"provider":"jina","model":"jina-reranker-v2-base-multilingual"}]}'
```

Both are passed through: weir replaces `model` with the target's model and returns the provider's answer, or its last error, as the provider sent it; there is no translation. Embeddings go to a provider's `openai` endpoint at `/embeddings` (`/v1/embeddings` or the deployment's URL on Azure OpenAI), so an `embedding` route's providers need one. Rerank goes to a provider's `rerank` endpoint at `/rerank`; the body is `model`, `query`, `documents`, `top_n` and `return_documents`. weir sends the number of results as `top_k` to a provider of the `voyage` preset and as `top_n` to the others, whichever the client used. The `siliconflow`, `voyage`, `jina` and `cohere` presets have a rerank endpoint; set `endpoints.rerank` for another provider.

Keys' `allowed` lists, routing, failover, cooldowns, budgets and the usage log work as for chat. Only input tokens are priced: weir reads them from the answer's `usage.prompt_tokens`, `usage.total_tokens`, `meta.tokens.input_tokens` or `meta.billed_units.input_tokens`, and estimates them from the request as budgets do when the answer has none. A budget reserves the estimated input. Context windows are not checked. The usage log names the client API `embedding` or `rerank`.

Gemini's own embeddings API (`embedContent`) and embeddings on Vertex AI and Bedrock are not supported; Gemini, Anthropic, Vertex AI and Bedrock providers cannot serve `embedding` routes. Cohere's embeddings are not reachable through its preset, which has only the rerank endpoint.

### Speech

A `transcription` route serves `POST /v1/audio/transcriptions` and `POST /v1/audio/translations`; a `speech` route serves `POST /v1/audio/speech`. Their providers need an `openai` endpoint: weir sends the request to its `/audio/transcriptions`, `/audio/translations` or `/audio/speech` (the `/v1/audio/...` or deployment URLs on Azure OpenAI) with the target's model, and returns the provider's answer, or its last error, as the provider sent it.

```sh
weir admin routes create -data '{"name":"stt","kind":"transcription","targets":[{"provider":"openai","model":"gpt-4o-mini-transcribe"},{"provider":"groq","model":"whisper-large-v3-turbo"}]}'
weir admin routes create -data '{"name":"tts","kind":"speech","targets":[{"provider":"openai","model":"gpt-4o-mini-tts"}]}'
curl $WEIR/v1/audio/transcriptions -H "Authorization: Bearer $KEY" -F model=stt -F file=@clip.m4a -F response_format=json
```

A transcription is a `multipart/form-data` upload with one file and text fields, at most `gateway.max_body_bytes` in all and 1 MiB of fields. weir keeps the first MiB of the file in memory and the rest in a temporary file, removed when the request ends, so that a failover sends the same file again without holding it in memory; each attempt streams it from there with the fields first, `model` replaced, and the file last. Every response format passes through: `json`, `text`, `verbose_json`, `srt`, `vtt` and `diarized_json`. With `stream=true` a provider that streams (OpenAI's GPT transcription models) answers with server-sent events, which weir relays as they come. Speech returns the audio as the provider streams it, in any `response_format`, or the events of `stream_format: "sse"`. Failover happens only before the first byte reaches the client, as for chat.

Rewrite rules apply: a transcription's text fields are rules' JSON members, each a string, an array of strings for a field that repeats such as `timestamp_granularities[]`, and members that rules add or change are sent as their text. Their dialect is `openai`. Keys' `allowed` lists, routing, failover, cooldowns, sticky sessions by `session`, budgets, the key rate limits (audio tokens count toward `tpm`) and the usage log work as for chat; the usage log names the client API `transcription`, `translation` or `speech`. Context windows do not apply.

Speech is metered by what the provider bills it by, in toll's meters:

| Request | When the provider reports tokens | Otherwise |
| --- | --- | --- |
| transcription, translation | `input_tokens` (text), `audio_input_tokens`, `output_tokens` from the answer's `usage`, or the `usage` of the stream's `transcript.text.done` event | `audio_seconds`: the answer's `usage.seconds` or `duration`, else the duration of the uploaded file |
| speech | `input_tokens` (text) and `audio_output_tokens` of the `speech.audio.done` event of `stream_format: "sse"` | `input_characters` of `input`, and `seconds` of the generated audio |

Seconds are rounded to the nearest second, and to one for any shorter audio, as OpenAI bills them. weir measures audio by reading its container, without decoding: WAV, MP3, AAC in ADTS, MP4 and M4A (fragmented ones too), FLAC, Ogg (Opus, Vorbis, FLAC) and WebM or Matroska, the last from its `Duration` or, as browsers' recorders leave it out, from its last block. Raw PCM speech (`response_format: "pcm"`) is taken as 24 kHz 16-bit mono, as OpenAI sends it, or at the request's `sample_rate`. A file weir cannot measure counts as 16 kbit/s compressed voice, which errs on the long side for voice and short for uncompressed audio.

Price a speech model by one of these: `audio_seconds` for Whisper (`toll.PerMinute` turns $0.006 a minute into a rate), `input_characters` for `tts-1`, or tokens for the GPT models, as LiteLLM's catalog does (`input_cost_per_second`, `input_cost_per_character`, `input_cost_per_audio_token`, `output_cost_per_audio_token`). Since a request is metered by tokens or by duration, never both, a price may carry both kinds of rate: a GPT transcription model with a per-second rate is priced even when it answers in `text`, which reports no tokens. A request whose meters have no rate is logged `unpriced`; the characters and seconds of speech count as one, priced when either is. Budgets reserve a generous estimate: the measured duration at 25 audio tokens and 10 text tokens a second for a transcription, and for speech its characters at two a second.

Speech goes only to OpenAI-compatible endpoints. OpenAI, Azure OpenAI, Groq, Mistral (transcription) and SiliconFlow serve these paths; set `endpoints.openai` for another provider. Gemini's audio, which takes audio in a generation request and returns speech as base64 PCM, and the Realtime APIs are not supported, nor are Vertex AI and Bedrock.

### Token counting

Non-streaming responses above 64 MiB fail with HTTP 502 and release the reservation. A stream without its protocol terminator records a stream error. Known usage is charged, with unresolved holds left for expiry. Server-mode members receive generic provider errors without provider account details. Personal mode keeps local worker diagnostics, including sign-in instructions.

Token counting shares the key rate limit and has a ten-second upstream budget. Token counting asks the first available target whose provider counts natively (Anthropic `count_tokens`, Gemini `countTokens`, OpenAI `responses/input_tokens`), preferring the client's API and translating the request otherwise. Only when none can does weir estimate: four bytes a token, with each image or other base64 blob counted as 1,600 tokens instead of its size. `X-Weir-Token-Count: upstream` or `estimate` says which.

## Cloud platforms

The `vertex`, `bedrock` and `azure-openai` presets reach models through a cloud platform, whose URLs, bodies and credentials differ from the vendors' own APIs. weir adapts each request; clients see the usual APIs. A provider's `options` hold the platform settings.

| Preset | Endpoints | Credential | Options |
| --- | --- | --- | --- |
| `vertex` | `anthropic` (Claude through `rawPredict` and `streamRawPredict`), `gemini` (`generateContent`) | a service account's JSON key, which weir trades for an OAuth access token (the JWT bearer grant, signed RS256 with [seal](https://github.com/luminyra/seal)) and keeps until five minutes before it expires; or an access token | `region` (default `global`), `project` (default the key's `project_id`) |
| `bedrock` | `anthropic` (Claude through `InvokeModel` and `InvokeModelWithResponseStream`) | `ACCESS_KEY_ID:SECRET_ACCESS_KEY`, with `:SESSION_TOKEN` for temporary credentials, signed with Signature Version 4; or a Bedrock API key | `region`, required |
| `azure-openai` | `openai`, `responses` | the resource's API key, sent as `api-key` | `resource`; `api_version` for the deployment URLs of that version, else the v1 API |

```sh
weir admin providers create -data '{"name":"vertex","preset":"vertex","options":{"region":"us-east5"},"credential":'"$(jq -Rs . key.json)"'}'
weir admin providers create -data '{"name":"bedrock","preset":"bedrock","options":{"region":"us-west-2"},"credential":"AKIA...:..."}'
weir admin providers create -data '{"name":"azure","preset":"azure-openai","options":{"resource":"my-resource"},"credential":"..."}'
```

A route target's `model` is the platform's model ID: `claude-sonnet-4-5@20250929` or `gemini-2.5-pro` on Vertex AI (Claude models go to the Anthropic endpoint, the rest to Google's), `us.anthropic.claude-sonnet-4-5-20250929-v1:0` or an inference profile ARN on Bedrock, the deployment name on Azure OpenAI. weir moves Claude's `anthropic-version` and `anthropic-beta` into the body as Vertex AI and Bedrock want them, and turns Bedrock's binary event stream into server-sent events. A custom provider can use a platform by setting `options.platform` to `vertex`, `bedrock` or `azure`; its endpoints may use the placeholders `{region}`, `{project}` and `{resource}`.

Bedrock does not count tokens through weir, so counting against it is estimated. Microsoft Entra ID sign-in for Azure OpenAI is not supported; use an API key. A refused service account key turns its credential off like a refused API key. A Vertex AI provider without `options.project` uses the project of its first enabled service account key for every credential; set `options.project` when its keys come from different projects.

## Credentials

A provider holds a pool of credentials: API keys of one account or of several, each sealed with its own ID, with a `label`, an optional `weight` and its own `disabled` state. `credential` when creating a provider adds one labelled `default`; `credentials` adds several:

```sh
weir admin providers create -data '{"name":"anthropic","preset":"anthropic","credentials":[{"label":"team-a","secret":"sk-ant-..."},{"label":"team-b","secret":"sk-ant-...","weight":2}]}'
weir admin providers credentials anthropic                      # list, without secrets
weir admin providers credentials anthropic add label=team-c secret=sk-ant-...
weir admin providers credentials anthropic update team-b weight=1 disabled=true
weir admin providers credentials anthropic remove team-c
weir admin providers test anthropic -model claude-sonnet-4-5 -credential team-b
```

Each request picks a target, then one of its provider's enabled credentials by weight; a sticky session keeps both. A rate limit, a refusal or a 403 concerns the credential that got it, so the next attempt may take another credential of the same provider. Updating a provider's `credential` replaces the secret of its only credential (an empty string removes it); a provider with several changes them one at a time. A new secret turns on a credential weir turned off. Secrets are write-only: the API and the audit log show labels, never secrets. A provider with no credential, such as a local Ollama, sends none.

## Routing and failover

A route's `strategy` says how it chooses among its targets:

| Strategy | Chooses |
| --- | --- |
| `priority` (the default) | the targets of the highest `priority` that can take the request, by `weight` among them |
| `weighted` | by `weight` among all targets |
| `fastest` | the target that answered fastest lately, then its fastest credential |
| `quota` | of the targets and credentials with allowance left, the one whose allowance renews soonest (see [Quotas](#quotas)) |

Within a target, a credential of its provider is chosen by the credentials' weights, or by speed under `fastest` and by quota under `quota`.

`fastest` ranks by what this instance measured of each target and credential: a moving average (each new request weighs 30%) of the time from sending a request upstream to the first byte the client got, and, from streamed replies, of the output tokens per second after it. The expected time of a reply of 256 tokens, the time to first token plus 256 tokens at the measured speed, ranks them; when a target has no measured speed yet, the time to first token alone ranks all of them. A target or credential never measured, or not since 10 minutes, goes first, so a new target is tried and a slow one that recovered is noticed; one request in 20 goes to a random target to measure it again. Priorities and weights play no part. The measurements are kept per instance and start afresh at a restart; `weir admin routes status NAME` shows them.

### Sticky sessions

Providers cache prompt prefixes for a few minutes, and a request that lands where its prefix is cached costs less and answers sooner. A route's `stickiness` keeps a client session in one place for that; the session is the key plus `X-Session-Id`, `Session_id` or `X-Claude-Code-Session-Id`, or the key alone without one.

| `stickiness` | Keeps a session |
| --- | --- |
| `auto` (the default) | on the target and credential that last served it, while their prompt cache is plausibly warm: for `gateway.cache_ttl` (5 minutes) after each request, or an hour after a request that marks a cache breakpoint with `"cache_control": {"ttl": "1h"}`. Once that time lapses the cache has gone cold, nothing is lost by moving, and the strategy chooses again, so sessions rebalance |
| `session` | on one target and credential for as long as they are healthy, chosen by weighted rendezvous hashing of the session, so every instance picks the same with no shared state, and only the sessions of a target or credential that leaves move |
| `off` | nowhere: the strategy chooses for every request |

Under `auto` the warm target goes first while it can take requests, whatever the strategy would choose; when it cannot, the strategy chooses and the session follows whatever serves it. Each instance remembers its sessions in memory, at most `gateway.max_sessions`, dropping cold ones first. With `gateway.share_sessions` the instances also share them through PostgreSQL: an instance that has not seen a session looks it up there, and each writes a session when it moves and at most every 30 seconds while it stays, so a session that alternates between instances behind a load balancer keeps its cache. Embedding, rerank, transcription and speech routes warm no prompt cache, so `auto` sends their requests by strategy; `session` still applies. `sticky` is `false` exactly when `stickiness` is `off`; setting only `sticky` sets `stickiness` to `auto` or `off`.

### Nested routes

A target may be another route of the same kind instead of a provider model: `{"route": "NAME", "priority": 5, "weight": 2}`. The outer route chooses among its members, nested routes included, by its own strategy and the targets' `priority` and `weight`; a nested route is one member, however many targets it has. When it is chosen, its own strategy chooses among its members, and so on down to a provider model, then a credential.

```sh
weir admin routes create -data '{"name":"cheap","strategy":"weighted","targets":[{"provider":"deepseek","model":"deepseek-chat","weight":2},{"provider":"moonshot","model":"kimi-k2"}]}'
weir admin routes create -data '{"name":"chat","targets":[{"route":"cheap","priority":10},{"provider":"openai","model":"gpt-5-mini"}]}'
```

Failover passes through nested routes: a failed provider model is left out for the rest of the request, so the next attempt chooses again from the top and the nested route offers its other targets first while it has usable ones; only when none is left does the outer route move to its next member. Cooldowns, credentials and context windows apply to provider models wherever they are nested. The outer route's stickiness holds all the way down: under `auto` the session stays on the provider model and credential that served it, and under `session` it is hashed at every level, so it stays on one path down; the nested routes' own stickiness plays no part. Usage, budgets and metrics name the route the client asked for, with the provider and model that served; `weir admin routes status NAME` lists the provider models of nested routes too, with the routes they come through under `via`.

Routes nest at most 3 levels below a route. The admin API refuses a target route that does not exist, is of another kind, leads back to the route, or nests deeper, and refuses to delete or rename a route that another targets. A route that still has such a target, from a database changed by other means, serves without its route targets and is reported at load like a target naming no usable provider.

### Rewrite rules

A route and a provider each take a list of `rewrite` rules, which change the request weir sends upstream: after translation, so in the API the provider speaks, before the cloud platforms' own shaping. A team can make a route of a model with thinking turned on, fill in the defaults a provider needs, strip what an OpenAI-compatible provider refuses, or cap the output asked for, without touching any client.

```sh
# Claude with thinking, as a route of its own.
weir admin routes create -data '{"name":"claude-think","targets":[{"provider":"anthropic","model":"claude-sonnet-4-5"}],
  "rewrite":[{"set":{"thinking":{"type":"enabled","budget_tokens":8000}},"cap":{"max_tokens":32000}}]}'
# What this relay refuses, and a header it wants.
weir admin providers update relay -data '{"rewrite":[{"dialects":["openai"],"remove":["parallel_tool_calls","service_tier"],
  "default":{"temperature":0.7},"headers":{"X-Relay-Team":"core"}}]}'
```

A rule applies to a request when its `models` (upstream model names or patterns with `*`) and `dialects` (`openai`, `responses`, `anthropic`, `gemini` or `rerank`, the API the provider speaks; speech is `openai`) match, either one empty matching everything. It changes the body by member paths, names joined with dots such as `thinking.budget_tokens`:

| Member | Does |
| --- | --- |
| `remove` | deletes the members listed |
| `default` | writes members the body does not have, making the objects on the way |
| `set` | writes members, replacing what the body has |
| `cap` | lowers a number above the limit to it; a member the body does not have stays absent |
| `headers` | sets upstream request headers; an empty value removes one |
| `auto_cache` | turns [prompt cache breakpoints](#prompt-cache-breakpoints) on or off |

A rule does `remove`, then `default`, `set` and `cap`. The rules of the route the client asked for apply first, then those of each nested route on the way, then the provider's, so the last word is the provider's. Arrays are replaced whole, not addressed inside. The members weir owns, `model`, `stream` and `stream_options`, cannot be changed, nor can the headers that carry credentials or frame the request; headers that rules set are shown by the admin API, so they must not hold secrets. Rules apply to chat, embedding and rerank requests and to their failover attempts, but not to token counting or probes. A rule that raises `max_tokens` is not seen by budgets, which reserve on the client's request, though the settlement charges what was used. A route or a provider has at most 32 rules; the admin API refuses one that changes nothing, a member path that is empty or deeper than 8 names, or a value that is not JSON. The attempt's span counts the rules applied in `weir.rewrite.rules`.

### Prompt cache breakpoints

The Anthropic API caches a prompt prefix only up to a `cache_control` breakpoint that the request marks. Claude Code marks its own, but a client that speaks the OpenAI APIs, which weir translates, or an SDK that does not bother, pays full price for the same prefix on every turn. With `gateway.auto_cache` on, the default, weir marks breakpoints on a request to an Anthropic endpoint, Claude on Vertex AI and Bedrock included, when it has none:

- on the last tool, which caches the tool definitions;
- at the end of the system prompt;
- on the last message and on the latest user message before it, which the previous turn marked last, so that each turn reads what the one before wrote.

These are at most the four breakpoints the API takes, with the default five-minute lifetime. A request with a single message gets no message breakpoint, since a one-off prompt gains nothing from a cache write, which costs more than plain input; thinking blocks and empty texts are passed over. A request that already has a `cache_control` anywhere is sent as it is. A prefix shorter than the model's minimum is not cached and costs nothing extra. Rewrite rules with `"auto_cache": false` turn it off for the routes, providers or models they match, and `true` turns it on where `gateway.auto_cache` is off. [Sticky sessions](#sticky-sessions) keep a session where its cache is warm; the attempt's span counts the breakpoints weir marked in `weir.cache.auto_breakpoints`.

### Failover

weir moves to the next target only before anything has been sent to the client; [lane](https://github.com/luminyra/lane)'s `Forwarder` runs the attempts, holding the response back until its first byte. What an upstream answer does:

| Answer | Effect |
| --- | --- |
| 429 | the credential cools down for that model for as long as `Retry-After`, `anthropic-ratelimit-*-reset` or `x-ratelimit-reset-*` say; next credential or target |
| 503, 529 | the target, every credential, cools down shortly; next target |
| 401, or 403 for the credential | the credential is turned off, in the database too, with the reason, or the provider when it has no credential; next credential or target |
| other 403 | the credential cools down for that model for `max_cooldown`; next credential or target |
| 404 | next target |
| 408, 5xx, a connection that was never made | counted for outlier ejection; next target |
| a connection that broke after the request was sent | counted for outlier ejection; 502 `upstream outcome unknown`, since the upstream may have run it |
| 2xx that breaks off, or cannot be translated, before its first byte reaches the client | counted for outlier ejection; next target |
| 400 or 413 saying the prompt exceeds the context window | the next target with a larger known context window, if one is available; else returned to the client |
| 400 and other 4xx | returned to the client; no failover |

### Context windows

weir knows a model's context window and output limit from the admin's model settings (`weir admin models update NAME context_window=200000 max_output_tokens=64000`), else from the synced models.dev catalog. Before choosing a target it estimates the request's input tokens as budgets do (see [Budgets](#budgets)) and skips a target whose window the request does not fit: when the input plus the request's `max_tokens` reach 95% of the window. A model whose window is unknown is assumed to fit. When no target fits, weir answers 400 in the client's API, naming the largest window. A provider that still refuses a prompt as too long (Anthropic's `prompt is too long`, OpenAI's `context_length_exceeded`, Bedrock's `Input is too long`) sends the request, before anything reached the client, to a target with a strictly larger known window, if one is available.

When a request sets no output limit and the upstream needs one (the Anthropic API), weir asks for the model's known output limit, at most `gateway.max_output_tokens` and the room the input leaves in the window; for a model whose limit is unknown, `gateway.default_max_tokens`.

When every credential of every target is cooling down for a rate limit, weir answers 429 with `Retry-After`. Retries draw on a retry budget, so a failing upstream does not multiply the load. Cooldowns are written to PostgreSQL and broadcast with `NOTIFY`, so every instance skips a credential another saw rate limited, and per-key request rates are counted in PostgreSQL with resil's shared limiter behind a local one. Turn a disabled credential back on with `weir admin providers credentials NAME update LABEL disabled=false`, and a provider with `weir admin providers update NAME disabled=false`.

### Probing and recovery

One instance at a time tests what is out of service and brings it back:

- a credential weir turned off because the provider refused it is tested with its models list, which costs nothing, or, where an endpoint has none (Vertex AI, Bedrock) or it fails for another reason, with a 16-token request for a model a route sends it. When the test succeeds, weir turns the credential on in the database, sends `credential.recovered` and tells every instance through `NOTIFY`. A provider without credentials that weir turned off is tested the same way and sends `provider.recovered`;
- a target cooling down for an overload, or a credential cooling down for a 403, is tested with a 16-token request; success ends the cooldown in every instance. A target of an `embedding` or `rerank` route is tested with a one-word embedding or a one-document rerank instead, a `transcription` target with half a second of silence as a WAV file, and a `speech` target with "ok" in the voice `alloy`. Rate limit cooldowns end when the provider said they would and are not tested.

The first test comes `probe.min_backoff` after the provider or target went out, and the wait doubles after each failure up to `probe.max_backoff`. A provider or credential an admin turned off (`disabled_by: admin`) stays off, and `no_probe: true` keeps the prober away from a provider and its credentials altogether. The instance that probes holds a lease in PostgreSQL, renewed every `probe.interval` for three intervals; when it stops it lets the lease go, and when it dies another instance takes over once the lease expires, starting its backoffs afresh. Turning a provider on and ending a cooldown are idempotent, so a success alerts once even across a change of holder.

## Quotas

Many upstreams sold as plans or prepaid accounts say what a key has left: a balance, or allowance windows that renew, such as a coding plan's five hours and week. A provider's `quota` says how weir reads them; weir reads each credential with its own secret, so an allowance per key is per credential and an account's balance shows on each of its keys.

| `kind` | Reads | Endpoint, by default from the provider's `openai` endpoint |
| --- | --- | --- |
| `deepseek` | the balance and whether it suffices ([Get User Balance](https://api-docs.deepseek.com/api/get-user-balance)) | `GET https://api.deepseek.com/user/balance` |
| `moonshot` | the available balance, in yuan on `api.moonshot.cn` and dollars on `api.moonshot.ai` ([Check Balance](https://platform.moonshot.cn/docs/api/balance)) | `GET …/v1/users/me/balance` |
| `openrouter` | the key's credit limit as a window (`total`, or `daily`, `weekly`, `monthly` renewing at the next UTC day, Monday or month) and each of its `budgets` with their `resets_at` ([Get current API key](https://openrouter.ai/docs/api-reference/api-keys/get-current-key)) | `GET …/api/v1/key` |
| `siliconflow` | `totalBalance` ([Get user info](https://docs.siliconflow.com/en/api-reference/userinfo/get-user-info)) | `GET …/v1/user/info` |
| `minimax` | the Token Plan's five-hour and weekly windows, in percent ([usage rules, API query](https://platform.minimax.io/docs/m-plan/usage-rules)); needs the plan's key | `GET https://api.minimax.cn/backend/account/token_plan/remains_percent`, `api.minimax.io` for a provider on `minimax.io` |
| `sub2api` | a [sub2api](https://github.com/Wei-Shaw/sub2api) relay key's quota, 5-hour, daily and weekly limits, a subscription's daily, weekly and monthly limits, or a wallet balance | `GET …/v1/usage` |
| `json` | any JSON endpoint, through paths | `url`, required |
| `off` | nothing, turning off the preset's reader | |

The `deepseek`, `moonshot`, `siliconflow` and `openrouter` presets read their quota without being asked; set `quota` to `{"kind":"off"}` to stop it. Other readers are set on the provider:

```sh
weir admin providers update minimax quota='{"kind":"minimax","low_balance":0}'
weir admin providers create -data '{"name":"relay","preset":"anthropic-compatible","endpoints":{"anthropic":"https://relay.example.com"},
  "credential":"sk-...","quota":{"kind":"json","url":"https://relay.example.com/v1/usage",
  "windows":[{"name":"5h","used":"rate_limits[window=5h].used","limit":"rate_limits[window=5h].limit","reset":"rate_limits[window=5h].reset_at"}],
  "balance":"balance","currency":"USD","low_balance":5}}'
```

A source is `{"kind", "url", "auth", "windows", "balance", "currency", "interval", "low_balance"}`. `auth` is how the `json` reader sends the credential: `bearer` (the default), `x-api-key` or `none`; the others send a Bearer token. A window is `{"name", "used" or "remaining", "limit", "reset", "unit"}`, each a path into the answer: members and array indexes joined by dots (`data.used`, `limits.0.used`), with `[name=value]` taking the element of an array whose member is that value. Numbers may be JSON strings and may end in `%`; `reset` is an RFC 3339 time or Unix seconds or milliseconds. A window's `name` gives its length when it is `5h`, `1d`, `7d`, `day`, `week`, `month` or another duration. `interval` is how often the credentials are read (default `quota.refresh`, 10 minutes, at least `1m`), and `low_balance` the balance under which `provider.balance_low` alerts.

One instance reads, holding the `quota` lease like the prober: every `quota.interval` it reads each credential of a provider that is on, whose last read is older than its interval or one of whose windows renewed since. What it reads is stored in `provider_quotas` and sent to every instance with `NOTIFY`. A read that fails, answers anything but 2xx or does not parse keeps the last windows and records the error; the windows of a failed read no longer steer routing, and a credential never read is unknown. Neither ever keeps a credential out.

**Resting.** A credential, or a provider without credentials, whose last read succeeded rests while it has nothing left: a window whose use reached its limit and has not renewed, a balance of zero or less, or the vendor saying it cannot be used (DeepSeek's `is_available`, sub2api's `quota_exhausted`). It rests until the latest renewal of its spent windows, in every instance, like a rate limit: when every candidate of a request rests or is rate limited, the client gets a 429 with `Retry-After` until the first renews. A spent window whose renewal is unknown, or a spent balance, rests until a read finds something left.

**The `quota` strategy.** It ranks each candidate credential, and each target as its best credential, in three tiers:

1. credentials with a window that renews and less than 90% used of every window, the one whose *decisive* window renews soonest first, compared to the hour. The decisive window is the longest one that renews (the week before the five hours), or with lengths unknown the one renewing last, since what is left of it is lost at its reset;
2. credentials with no renewal known: no windows, a balance only, never read or the last read failed;
3. credentials with a window at 90% or more, the least used first.

Ties go by weight, as `weighted` does. Spent credentials rest and are not ranked at all. Priorities play no part.

`weir admin providers quota [NAME]` shows each credential's windows, balance, last read and error, and whether it rests and until when; `weir admin providers quota NAME refresh` reads them now.

## Applications and model grants

An application owns its model grants and can have multiple keys. Each key still belongs to a member for accountability. The client chooses an alias for each call. Discovery, token counting, direct model access and inference enforce the intersection of the application grants and the key policy.

```sh
# Team example using an existing member and public route names
bin/weir admin apps create name=editor 'allowed=["fast","long"]'
bin/weir admin keys create member=alice application=editor name=backend
bin/weir admin keys create member=alice application=editor name=indexer 'allowed=["fast"]'
bin/weir admin budgets set application:editor month=100
bin/weir usage -all -by application
bin/weir usage -application editor -by key
bin/weir admin apps update editor 'allowed=["long"]'
```

New applications start with no grants. Use exact public names or a single `"*"` for unrestricted model access. Keys inherit grants when `allowed` is omitted. On new keys and updates an explicit `allowed=[]` denies all models. Use `inherit=true` on a key update to restore inheritance. A key cannot move between applications. Existing keys migrate to `default` with their previous permissions and hashes. Issuance without `application` also uses the default. Earlier usage stays unattributed. Self-service key and usage queries are scoped to the caller's member and application.

An application may record the ward app it serves: `weir admin apps update editor ward_issuer=https://ward.example ward_app_id=editor`, and clearing both fields unlinks it. weir checks the link with ward before it saves it, over ward's gRPC API with the app's secret key from `ward.secret_keys`: ward must know the app and accept the key. Without `ward.address` weir refuses links. A link grants no model access and does not turn a ward token into an inference key; keys, grants and usage stay weir's, so unlinking changes no key ID or budget.

For personal mode use the loopback control key to manage applications and keys, inspect status and read usage and audit records. The member defaults to `local`. Personal mode does not enforce monetary budgets.

```sh
(
  export WEIR_SERVER=http://127.0.0.1:8787
  export WEIR_KEY="$(cat ~/.weir/control-8787.key)"
  bin/weir admin apps create name=editor 'allowed=["codex","claude"]'
  bin/weir admin keys create application=editor name=backend
)
```

Use the issued inference key in the client. Only the original personal key can query or refresh subscription quotas.

## Members and ward

weir runs in one of two ways.

**Standalone**, without `ward.issuer`, weir keeps its own members. `weir admin bootstrap` makes the first admin and an admin key; admins add members with `weir admin members create` and issue keys to them. Admin keys call the admin API.

**With ward**, ward is the identity source. The admin API and the CLI take ward access tokens of `ward.apps`, besides keys: a bearer token that is a JWT is checked against ward's public keys, without calling ward. The first call of a ward user makes their member, keyed by ward app and user ID; each later call brings the member's email and role up to date with the token. A user with one of `ward.admin_roles` is an admin; with `ward.member_roles` set, a user with none of them is refused.

```sh
export WEIR_TOKEN=eyJ...                       # a ward access token of one of ward.apps
bin/weir me                                    # your member, made on this first call
bin/weir me keys create name=laptop            # an inference key for yourself, shown once
bin/weir me keys revoke <id>
```

Ordinary members can issue keys only for `default`. Their RPM may inherit the default or be lower, and so may their TPM; when `gateway.default_tpm` is unlimited they may set any. When the default is unlimited, self-service keys must inherit it. Administrators can choose other applications and rates. Each key ID has its own bucket at its current RPM. Each instance keeps up to 100,000 buckets, evicting the least recently used at capacity and reclaiming buckets idle for five minutes on the next access. Store errors are logged at most once per minute. The shared counter namespace changes to weir_rpm, so allow a fresh rate window during rollout.

Model calls keep using weir keys, which only the members of ward users get in this mode: a member makes and revokes their own keys under `/weir/v1/me/keys`, and an admin may issue them as before. Members are not made by hand, nor bootstrapped. A project with `ward_organization_id` stands for that ward organization: a key a member makes while their token acts for the organization goes to the project, and a member who is not an admin may name no other project.

ward tells weir of its users by webhook (`ward.webhook`) or over NATS JetStream (`ward.events`), or both: an event that arrives twice changes nothing the second time. When ward disables or deletes a user, weir disables the member and revokes every key of theirs in one transaction, with an audit entry, and every instance stops accepting them at once. An admin turns the member back on with `weir admin members update NAME disabled=false`; the revoked keys stay revoked.

Members and keys that existed before ward was configured keep working, and admins manage them as before.

## Rate limits

A key may make `rpm` requests and use `tpm` tokens a minute, or else `gateway.default_rpm` and `gateway.default_tpm`; zero is no limit. Tokens are the uncached input, cache writes and output of each request; cache reads do not count, as in Anthropic's own input limits, so that an agent rereading a long cached context is not held back by it.

Both are counted per key in PostgreSQL, shared by every instance. Requests are counted as they start. Tokens are counted when a request ends, into a sliding minute weighed from two fixed ones, and a request is admitted while the key's count is under its limit: requests in flight are not counted yet, so a key may go over by what they use. A key over either limit gets a 429 in the client's API with `Retry-After`, recorded as `key_rate_limit` or `key_token_limit`. When the counters cannot be read, requests are admitted and the error is logged. Embeddings and rerank count their input tokens, speech its text and audio tokens; token counting counts toward `rpm` only.

```sh
weir admin keys update KEY tpm=200000
```

## Budgets

A team budget belongs to an application (`application:<name or id>`), a key (`key:<id>`), a member (`member:<name or id>`) or a project (`project:<name or id>`) and has limits in US dollars over `day`, `week`, `month` or a rolling duration such as `5h`. A request is charged once per applicable subject, including the application across key rotations.

Before a request goes upstream, weir reserves its most expensive outcome: its estimated input tokens at the input price (the body at four bytes a token, with each image or other base64 blob counted as 1,600 tokens instead of its size), plus the request's `max_tokens` (or `gateway.default_max_tokens`) at the output price. The gateway assigns a unique reservation ID independently of the client correlation ID. It settles observed cost and releases confirmed failures. A lost response or interrupted stream without known cost leaves a pending reservation until the configured hold expires. The gateway avoids replaying a transport failure when dispatch may already have occurred. A request that does not fit gets a 429 in the client's API with `Retry-After` when the window will free enough room; a request that could never fit gets none.

## Usage and prices

Every request is logged in `usage_logs`, partitioned by month: application, member, key, project, route, the client's session (`X-Session-Id`, `Session_id` or `X-Claude-Code-Session-Id`, at most 128 characters), provider, the label of the credential that served it, upstream model, dialects, status, error kind, attempts, input, cache and output tokens, audio tokens, seconds of audio and characters spoken, cost, time to first byte, duration and the W3C trace ID. The writer is asynchronous and batched; a full buffer drops records rather than slow requests, and shutdown writes what is left.

A model's price comes from the database (`weir admin models set NAME -data '{"price":{...}}'`), then `pricing.catalog_file`, then the synced LiteLLM catalog, then `pricing.litellm_file`, trying `preset/model` after `model`. Prices are toll prices: rates in dollars per million tokens by meter, with tiers and service tiers. `pricing.fallback` prices the models no source prices. A model with neither is refused, with a 403 in the client's API, to keys whose application, key, member or project has budget limits; keys without limits are served and the request is logged with `unpriced` set. `weir admin models unpriced` lists the routed models without a price, and weir logs a warning for each at startup and on every reload.

### Model catalog

weir keeps two public catalogs in PostgreSQL: [models.dev](https://models.dev)'s model metadata (context window, output limit, modalities, reasoning, tool use) and LiteLLM's price list, imported with `toll.ImportLiteLLM`. Every `catalog.interval` one instance fetches them, claimed through the database so the instances do not all fetch, stores what it read and tells the others to load it. A fetch that fails, answers anything but 200, exceeds `catalog.max_bytes` or does not parse keeps the last good copy and records the error. The admin's own models win over the catalog, for prices, context windows and output limits alike: `weir admin models set` replaces a model's settings, `weir admin models update` changes the ones it names.

Each sync logs the models that came, went and changed price, and with `catalog.alert` sends them as a `catalog.changed` alert. `weir admin catalog sync` syncs at once; `weir admin catalog` shows each source's last sync and error; `weir admin catalog get MODEL` shows what weir knows of a model and the price it charges. Fetches use the environment's proxy settings, retry transient failures and time out after `catalog.timeout`.

## Alerts

weir posts alerts to webhooks through a hail queue in PostgreSQL, retried with backoff for up to 72 hours:

| Type | When |
| --- | --- |
| `credential.disabled` | a provider refused one of its credentials, or an admin turned one off; names the provider and the credential's label |
| `credential.recovered` | an admin turned a credential on again, or a probe found it working |
| `provider.disabled` | an admin turned a provider off, or a provider without credentials refused a request |
| `provider.recovered` | an admin turned it on again, or a probe found it working |
| `budget.threshold` | spending crossed a threshold of `alerts.thresholds`, once per window period |
| `key.expiring` | a key expires within `alerts.key_expiry_warning`, once per expiry |
| `catalog.changed` | a catalog sync added, removed or repriced models, with `catalog.alert` |
| `provider.quota_low` | a read found a credential's allowance window used to `alerts.quota_threshold` or more, once per window and renewal |
| `provider.balance_low` | a read found a credential's balance under its quota's `low_balance`, at most once a day |
| `alert.test` | `weir admin alerts test NAME` |

An endpoint's `format` is `standard` (Standard Webhooks JSON, `{"type", "timestamp", "data"}`, signed with a `whsec_` secret that weir generates and shows once when none is given), `feishu` (also for Lark, Feishu's international edition), `wecom`, `dingtalk` or `slack`: a chat message that [hail/bot](https://github.com/luminyra/hail#alert-chat-bots) renders, titled `[weir]` and the alert's kind, with its severity as the color or label: a Feishu card with a red (critical), orange (warning), blue (info) or green (enabled again) header, WeCom or DingTalk markdown, or Slack blocks with a plain text fallback. Feishu and DingTalk bots with a signing secret take it as `secret`; weir signs each attempt when it is sent. Feishu, WeCom and DingTalk bots answer HTTP 200 even when they refuse a message, so weir reads their error code and retries a refused alert like a failed one. `events` filters by type, such as `["budget.*"]`. Manage endpoints with `weir admin alerts create name=ops url=https://... format=slack`; the API shows only the URL's host, since bot URLs carry credentials, and never the secret. Endpoints may not resolve to private addresses unless `alerts.allow_private_networks` is set.

## Admin API

Under `/weir/v1/`, JSON in and out, authenticated with a key like the model APIs or, when ward signs members in, with a ward access token. `/weir/v1/admin/...` needs an admin key, a key with `admin: true` of a member with role `admin`, or the token of an admin. Every change is written to the audit log and reaches every instance at once through PostgreSQL `LISTEN`/`NOTIFY`.

| Path | Methods |
| --- | --- |
| `/weir/v1/me`, `/me/keys`, `/me/usage`, `/me/budgets` | GET: the caller's member, keys, usage and budgets; `/me/usage` takes `by`, `from`, `to` and `session` like `/admin/usage`; with a ward token, `/me` shows the ward identity, and keys and usage span every application |
| `/me/keys` POST | with a ward token: `{"name", "application", "project", "allowed", "rpm", "tpm", "expires_at"}` makes a key for the caller, never an admin key, and returns it once |
| `/me/keys/{id}` DELETE | revokes a key of the caller's and returns it |
| `/admin/apps`, `/admin/members`, `/admin/projects`, `/admin/keys`, `/admin/providers`, `/admin/routes` | GET, POST; `/{id}` GET, PATCH, DELETE; `{id}` is an ID or a name |
| `/admin/keys` POST | returns the key once, as `key` |
| `/admin/keys/{id}` PATCH | `{"revoked": true}` revokes |
| `/admin/providers/{id}/test` POST | `{"model": "...", "dialect": "", "credential": ""}` sends a small request to each endpoint, with the named or the first enabled credential, and reports status, latency and the reply; a model of an `embedding` or `rerank` route is tested with an embedding or a rerank |
| `/admin/routes/{id}/status` | GET: each target and credential of the route as this instance sees it: `available`, `cooling_until`, `rate_limited`, and the measured `ttft_ms`, `tokens_per_second`, `samples` and `measured_at` |
| `/admin/quota`, `/admin/providers/{id}/quota` | GET: the quota of each credential of every provider with a quota source, or of one: `source`, `windows` (`name`, `used`, `limit`, `unit`, `resets_at`, `span`), `balance`, `currency`, `available`, `read_at`, `error`, `error_at`, `exhausted` and `rests_until` |
| `/admin/providers/{id}/quota/refresh` | POST: reads the provider's quotas now and shows them |
| `/admin/providers/{id}/credentials` | GET, POST `{"label", "secret", "weight", "disabled"}`; `/{cred}` GET, PATCH, DELETE; `{cred}` is an ID or a label; not paged |
| `/admin/models`, `/admin/models/{name}` | GET; PUT replaces `{"price", "context_window", "max_output_tokens"}`, PATCH changes the members it names, DELETE |
| `/admin/models/unpriced` | GET: route targets whose models have no price |
| `/admin/alerts`, `/admin/alerts/{id}` | GET, POST; GET, PATCH, DELETE |
| `/admin/alerts/{id}/test` POST | sends a test alert at once and reports `ok` and `error` |
| `/admin/budgets`, `/admin/budgets/{subject}` | GET with spending; PUT `{"limits": [...]}`, DELETE |
| `/admin/usage` | GET `?by=application\|member\|project\|key\|route\|provider\|credential\|model\|day\|session&from=&to=&application=&member=&project=&session=`; each row totals requests, errors, input, cache and output tokens, `audio_tokens`, `audio_seconds`, `characters` and cost |
| `/admin/usage/recent`, `/admin/audit` | GET `?application=&member=&session=&trace_id=` on recent usage |
| `/admin/catalog` | GET: each catalog source's last sync, model count and error |
| `/admin/catalog/sync` | POST: syncs the catalogs at once and reports what changed |
| `/admin/catalog/models/{name}` | GET: a model's synced metadata, the admin's override, and the context window, output limit and price weir uses |
| `/admin/status`, `/admin/presets` | GET |

Lists take `?limit=` (default 50, at most 500) and `?after=`, and answer with `next`, the cursor of the following page, until the last one.

A route is `{"name", "kind", "description", "strategy", "stickiness", "sticky", "targets", "rewrite"}`; `strategy` is `priority`, `weighted`, `fastest` or `quota`; `stickiness` is `auto` (the default), `session` or `off` (see [Sticky sessions](#sticky-sessions)); `kind` is `chat` (the default), `embedding`, `rerank`, `transcription` or `speech`, and the providers of an `embedding`, `transcription` or `speech` route must have an `openai` endpoint, those of a `rerank` route a `rerank` one. A target is `{"provider", "model", "priority", "weight"}` or, for a [nested route](#nested-routes), `{"route", "priority", "weight"}`.

A provider's `quota` is its quota source (see [Quotas](#quotas)); a PATCH replaces it whole, and `null` goes back to the preset's. A route's or a provider's `rewrite` is its list of [rewrite rules](#rewrite-rules); a PATCH replaces it whole, and `[]` clears it.

Provider credentials are write-only: the API shows `has_credential` and each credential without its `secret`.

## Operating

- Run several instances against one database for availability; each reloads on notifications and every `reload_interval`. Cooldowns, key request rates and alert deliveries are shared through the database, and catalog syncs, probing and quota reads are claimed there by one instance at a time. `session` stickiness needs no sharing; `auto` keeps sessions per instance unless `gateway.share_sessions` is on, so behind a load balancer without client affinity turn it on.
- An hourly task creates the coming usage partitions, drops those past `usage.retention`, and sweeps expired cooldowns, rate counters and alert claims.
- Keep `internal.address` private; it serves `/metrics` (see [Observability](#observability)).
- Rotate the sealing key by moving it to `secrets.previous` under its ID and setting a new `secrets.key` and `secrets.key_id`; weir seals every credential again at startup.
- The cost metric is now `weir_cost_usd_total` (it was `weir_cost_USD_total`); update queries and recording rules of your own.
- Upstream requests use the environment's proxy settings, or a provider's own `proxy`.

## Observability

weir records traces, metrics and logs with [obs](https://github.com/luminyra/obs) and [sl](https://github.com/luminyra/sl), and ties them together by the W3C trace ID: one request's spans, its log records and its usage record share a `trace_id`.

### Traces

The public listener continues the trace a client sends in `traceparent`, or starts one. A chat request with one failover looks like this:

```text
POST /v1/messages                  server    http.route, http.response.status_code
└─ gateway claude                  internal  the route: resolution, budget hold, failover
   ├─ SELECT keys                  client    a database statement, through cask
   ├─ chat claude-sonnet-4-5       client    attempt 1: weir.outcome=failover, error.type=overloaded
   │  └─ HTTP POST                 client    the request to the provider, which receives traceparent
   └─ chat claude-sonnet-4-5       client    attempt 2: weir.outcome=success, gen_ai.usage.*
      └─ HTTP POST                 client
```

| Span | Attributes |
| --- | --- |
| server, `METHOD route` | as in the OpenTelemetry HTTP conventions; the route is the API's pattern, such as `/v1/chat/completions` or `/v1beta/models/{call}` without the model, or the admin API's, such as `/weir/v1/admin/routes/{id}` |
| `gateway ROUTE` (`gateway` while the model is unknown) | `gen_ai.operation.name`, `gen_ai.request.model` and `weir.route` (the route asked for), `weir.client_api`, `weir.request_id`, `weir.member`, `weir.key_id`, `weir.session`, `weir.candidates`, `weir.attempts`, `weir.cost_usd`, `weir.error_kind`, `gen_ai.request.stream`, `gen_ai.response.time_to_first_chunk` (seconds, for a stream); events `budget reserved` (`weir.budget.estimate_usd`), `budget settled` or `budget released`, and `target skipped` |
| `OPERATION MODEL`, one per attempt | `gen_ai.operation.name` (`chat`, `generate_content`, `embeddings`, `rerank`, `transcription`, `translation`, `speech`), `gen_ai.provider.name` (such as `anthropic`, `gcp.vertex_ai`, `aws.bedrock`, else the preset), `gen_ai.request.model` (the upstream model), `gen_ai.request.max_tokens`, `gen_ai.request.stream`, `server.address`, `server.port`, `weir.provider`, `weir.credential` (the label), `weir.upstream_api`, `weir.attempt`, `weir.rewrite.rules`, `weir.cache.auto_breakpoints`, `weir.outcome` (`success`, `failover`, `failed` or `canceled`), `error.type` (weir's error kind, such as `rate_limit`, `overloaded` or `connection`), `weir.cooldown` and `weir.cooldown_seconds`, `weir.disabled`, and on success `gen_ai.usage.input_tokens` (cache included), `gen_ai.usage.output_tokens`, `gen_ai.usage.cache_read.input_tokens`, `gen_ai.usage.cache_write.input_tokens`, `gen_ai.usage.reasoning.output_tokens`, `weir.audio.seconds`, `weir.audio.tokens` and `weir.audio.characters`; a stream's attempt has a `first chunk` event and ends when the stream does |

The GenAI attributes follow the [OpenTelemetry GenAI conventions](https://github.com/open-telemetry/semantic-conventions-genai), weir's own are under `weir.`. Spans never hold prompts, responses, keys or other secrets. A failed attempt is a span error; the gateway span is one only for a 5xx, since a 4xx is the client's.

Background work runs in traces of its own, one per run: `probe`, `quota.refresh`, `catalog.sync`, `config.reload`, `maintenance`, `keys.expiry`, `usage.write` and `deliver <alert type>` (from otelhail, in the trace that raised the alert, with `hail.events`, `hail.attempt.duration` and `hail.event.age` metrics), with the provider, catalog and webhook requests they make as client spans. The internal listener (`/livez`, `/readyz`, `/metrics`) is not traced.

Spans are exported when `telemetry.otlp_endpoint` names an OTLP/gRPC collector, such as an OpenTelemetry Collector, Jaeger or Tempo; `telemetry.trace_sample_ratio` samples new traces, while a request that arrives with a trace follows its caller's decision. Without an endpoint, nothing is exported, but requests are still traced so that their logs and usage share a trace ID. `OTEL_SERVICE_NAME` and `OTEL_RESOURCE_ATTRIBUTES` override the service name `weir` and add resource attributes:

```toml
[telemetry]
otlp_endpoint = "otel-collector:4317"
otlp_insecure = true
trace_sample_ratio = 0.1
```

### Logs and usage

Logs are JSON or text on standard error (`log.level`, `log.format`), with credentials masked. Every record logged during a request or a background run carries `trace_id` and `span_id`, as does the access log line of each request (`access_log`). The usage record keeps the trace ID: `weir admin usage recent -trace ID` and `GET /weir/v1/admin/usage/recent?trace_id=ID` find a request from a trace or a log line, and its `trace_id` leads back to its spans.

### Metrics

`/metrics` on `internal.address` serves the metrics in Prometheus form, and `telemetry.otlp_endpoint` exports them every `telemetry.metric_interval` too. obs records the standard `http_server_request_duration_seconds` and `http_server_active_requests` by `http_route`, and `http_client_request_duration_seconds` for the requests to providers, catalogs and webhooks. weir's own:

| Metric | Labels | Meaning |
| --- | --- | --- |
| `weir_token_counts_total` | none | authenticated token counting requests, including rate-limited requests |
| `weir_requests_total` | `route`, `provider`, `model`, `member`, `client_dialect`, `upstream_dialect`, `status`, `error` | model requests, by the target that answered last. The route label uses the configured name, `unknown` before resolution, or `direct` for synthetic provider routes; `error` is weir's error kind, such as `budget`, `rate_limit` or `unavailable` |
| `weir_upstream_errors_total` | `provider`, `model`, `credential`, `status`, `kind` | every failed upstream attempt, failed over or not |
| `weir_request_duration_seconds` | `provider`, `model` | time to the end of a request, a histogram |
| `weir_time_to_first_byte_seconds` | `provider`, `model` | time until the first byte reached the client, a histogram |
| `weir_tokens_total` | `provider`, `model`, `member`, `type` | tokens: `input`, `cache_read`, `cache_write`, `output`, `audio_input`, `audio_output` |
| `weir_cost_usd_total` | `provider`, `model`, `member`, `project` | cost at provider prices, in dollars |
| `weir_cooldowns_total` | `provider`, `model`, `credential`, `reason` | credentials and targets sent to cool down: `rate_limit`, `overload` (the whole target, no credential), `forbidden` |
| `weir_targets_cooling` | `provider`, `reason` | targets and credentials cooling down now: `rate_limit` or `other` |
| `weir_credential_disables_total` | `provider`, `credential` | credentials turned off because the provider refused them |
| `weir_credentials_disabled` | `provider`, `credential`, `by` | 1 for a credential off now, by `auto` or `admin`, else 0 |
| `weir_provider_disables_total` | `provider` | providers without credentials turned off because the provider refused a request |
| `weir_providers_disabled` | `provider`, `by` | 1 for a provider off now, by `auto` or `admin`, else 0 |
| `weir_probes_total` | `provider`, `kind`, `result` | probes of providers, credentials and targets out of service; `kind` is `provider`, `credential` or `target` |
| `weir_target_ttft_seconds` | `provider`, `model` | this instance's moving average of a target's time to first token, which `fastest` ranks by |
| `weir_target_output_tokens_per_second` | `provider`, `model` | this instance's moving average of a target's output speed in streamed replies |

[deploy/grafana/weir-dashboard.json](deploy/grafana/weir-dashboard.json) is a Grafana dashboard over them: traffic by route, provider, member and API, errors, latency and time to first byte percentiles, the speeds `fastest` measured, tokens, cost by provider, member, model and project, and provider health, with data source, provider, model and member variables. Import it in Grafana under Dashboards, New, Import. [deploy/prometheus/weir-alerts.yaml](deploy/prometheus/weir-alerts.yaml) holds alerting rules: an instance down, a high error ratio, a route with no provider, a provider or credential left off, a provider failing, long rate limits, a slow first byte, failing probes and an hourly spending threshold; add it to `rule_files` and tune the thresholds. `go test ./deploy` checks that both parse and query only metrics weir exports.

The GenAI metrics of the OpenTelemetry conventions, such as `gen_ai.client.token.usage`, are not recorded: the token, cost and latency metrics above carry the same measurements with the route, member and credential labels the dashboard uses, and recording both would double the series.

## Architecture

weir is a modular Go monolith over one PostgreSQL schema, laid out in hexagonal layers:

| Package | Holds |
| --- | --- |
| `internal/domain/...` | aggregates and their rules: `access` (members, projects, keys, ward identities), `app` (applications and grants), `upstream` (providers, their endpoints, credentials, quotas), `routing`, `pool`, `spend`, `alert`, `audit`, `usage` |
| `internal/application/...` | use cases, one package per capability, with the ports they need: `members`, `apps`, `providers`, `routes`, `budgets`, `alerting`, `reports`, `pools`, `identity`, and `inference`, which admits and charges a model call and routes it: the served snapshot, candidate targets and credentials, strategies and stickiness, cooldowns and outlier ejection, context windows, and the quota view and its poller |
| `internal/port/...` | inbound adapters: `gateway` (the model APIs and their dialects, translated by its `translate` package over [loom](https://github.com/luminyra/loom), the upstream relay with failover on [lane](https://github.com/luminyra/lane)'s Forwarder, and probing), `admin` (the admin API, over the application services only), `console` (the embedded web console) and `cli` |
| `internal/adapter/...` | outbound adapters: `persistence` (cask over PostgreSQL), `provider` (endpoints, request shapes and credentials, with `cloud` for Vertex AI tokens, AWS signatures and Bedrock event streams), `quota`, `catalog`, `pricing`, `alerts` and `ward` (token verification, app checks and user events) |
| `internal/compose` | the application services built over the adapters, shared by both composition roots |
| `internal/weir` | the composition roots of the team server and of personal mode: [ioc](https://github.com/luminyra/ioc) containers of adapters, use cases and the process, run by [srv](https://github.com/luminyra/srv) |
| `internal/personal` | personal mode's subscription workers, account pool, quota readings and local control, and the `weir auth` commands |

Dependencies point inward: ports and adapters depend on the application and the domain, never the reverse, and only the composition roots wire concrete types together. The gateway reaches providers, prices, the catalog and quota sources only through the interfaces of `inference`, which `internal/weir` fills with the adapters. `TestLayers` in `internal/weir` fails the build when a port, the application, the domain or `internal/personal` imports an adapter, or the application or the domain a port, directly or through another package.

A model call goes through admission, routing, reservation, execution and settlement. Authorization reads the current key, member, application and budget policies together on each admission, so revocations and disabled members take effect at the next admission against the committed database state. Budget is reserved before dispatch and no database transaction is held open during an upstream call. weir tells apart a request refused before dispatch, a confirmed failure and an outcome it cannot know: it never replays a call the upstream may have accepted, and once response bytes reach the client, a failed stream ends on that upstream. A change made through the admin API is written with its audit entry and a workspace revision in one transaction, and PostgreSQL notifies every instance on commit; instances also reread on startup, on reconnect and every `reload_interval`.

Provider protocols, authentication and quota readers are built in as Go adapters; there is no plugin SDK, apart from the [OpenCode compatibility layer](#opencode-provider-plugins) of personal mode.

Not built yet: remote executors on users' machines bound to the accounts they hold, several workspaces in one schema, a management gRPC API, and explicit account selection and switching rules for personal subscriptions.

## Development

```sh
make test          # unit tests
make integration   # unit and integration tests against a disposable PostgreSQL in Docker
make check         # formatting, tidiness, vet and coverage, integration tests included
make console       # build the web console from internal/port/console/web into internal/port/console/dist
make console-check # lint and test the console, and check that its committed build is current
```

The console needs Node.js 24 and pnpm 12 to build, not to run. After changing `internal/port/console/web`, run `make console` and commit `internal/port/console/dist` with the source; CI fails when they differ. For live reloading, run `pnpm dev` in `internal/port/console/web` against a running weir: `WEIR_SERVER=http://127.0.0.1:8080 pnpm dev`, with `WEIR_MODE=personal` for a personal gateway.

Set `WEIR_TEST_DATABASE_URL` to use an existing database instead of Docker; each test gets its own schema.

## API key invalidation

Every authenticated request reads current key and member access from PostgreSQL during admission. A committed revocation takes effect on the next request, even on a replica with a cached secret. Requests already admitted can finish.

PostgreSQL LISTEN/NOTIFY refreshes local secret lookup caches. A notification, reconnect or periodic reload clears the cache even when configuration loading fails. The cache TTL bounds reuse of a secret lookup after a missed notification. No NATS or ward connection is required.

## Upgrade notes

weir creates its schema at start from one migration, `0001_init`. Until 1.0 that migration changes in place instead of gaining new ones, so drop and recreate the database when you upgrade. The [CHANGELOG](CHANGELOG.md) lists what each release changes.

## License

MIT
