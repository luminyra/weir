<img align="right" src="https://images.luminyra.dev/luminyra/github/weir/logo-v5.webp" alt="A wooden spillway directing a stream through one channel." width="96" height="96">

# weir

A model gateway for a team, assembled from the [Luminyra](https://github.com/luminyra) libraries. One binary and a PostgreSQL database give you:

- one endpoint with application-scoped keys for the OpenAI Chat Completions, OpenAI Responses, Anthropic Messages and Gemini APIs, so that Claude Code, Codex, SDKs and editors all point at the same place, plus OpenAI embeddings, Cohere-style rerank, OpenAI's Decisions API, OpenAI's image generation and edits and OpenAI's speech-to-text and text-to-speech APIs;
- routes: a model name that clients ask for, served by one or more provider models or other routes, with priority, weighted, fastest-first or quota-aware choice, sessions kept on a warm prompt cache, and failover before the first byte;
- translation between the four APIs when a route's provider speaks another one ([loom](https://github.com/luminyra/loom));
- [web search](#web-search) asked for once in any API and sent as each vendor's native search, with the sources and citations returned in one shape and each search priced;
- rewrite rules on routes and providers that set, default, cap or remove members of the upstream request and its headers, and prompt cache breakpoints marked on Anthropic requests that have none;
- providers from built-in presets (Anthropic, OpenAI, Gemini, DeepSeek, Moonshot, Zhipu, Bailian, MiniMax, Volcengine, SiliconFlow, OpenRouter, xAI, Mistral, Groq, Ollama, Voyage AI, Jina AI, Cohere, Tencent TokenHub, Baidu Qianfan, iFlytek Spark), the cloud platforms (Claude and Gemini on Vertex AI, Claude on Amazon Bedrock, Azure OpenAI) or any OpenAI- or Anthropic-compatible endpoint, each with a pool of credentials sealed in the database;
- per-credential concurrency limits across replicas, cooldowns from provider rate-limit headers, outlier ejection, and credentials turned off when a provider refuses them;
- balances and plan allowance windows read from the vendors' usage endpoints, subscription windows (ChatGPT through Codex, Grok, GLM Coding Plan, Kimi Code, MiniMax), new-api and sub2api relays or any relay's through JSON paths, and balances an admin sets for vendors that tell none, so that a spent credential rests until its window renews, low balances alert, and Prometheus gauges and alert rules watch them;
- spending limits per application, key, member and project, by day, week, month or a rolling window, reserved before a request and settled at its real cost ([toll](https://github.com/luminyra/toll)), and requests and tokens per minute per key;
- shared concurrency limits per application, member and key, with the rejecting scope shown in recent requests;
- opt-in [content safety](#content-safety) policies per application or route that log, mask or block listed words, personal data and secrets in requests and answers, streamed ones included;
- an opt-in [MCP gateway](#mcp-gateway): one Model Context Protocol endpoint with the tools of the MCP servers granted to an application, their credentials kept in weir, with allow lists, rate limits and a call log;
- a usage log of every request with tokens, cost and latency, by the application's own [end users](#end-users) too, and Prometheus metrics;
- an admin HTTP/JSON API, a command line and a [web console](#web-console) in Deck with [ward](https://github.com/luminyra/ward) sign-in.

<p align="center"><img src="https://images.luminyra.dev/luminyra/github/weir/cover-v4.webp" alt="Water spills over a stone weir as a red leaf floats downstream." width="640"></p>

**Client SDKs** · [TypeScript](sdk/typescript) · [Swift](sdk/swift) · [Kotlin](sdk/kotlin)

Use these clients for personal keys, usage and budgets. For inference, point the provider SDK at the gateway. See the [Go SDK](sdk/go) for backend metering.

## Status

weir keeps its state in PostgreSQL, one schema per gateway. See [application grants](#applications-and-model-grants) to set up who may call which models.

Released as v0.x: the schema, the configuration and the admin API may still change between minor versions; the [CHANGELOG](CHANGELOG.md) lists each change. Build it from a checkout:

```sh
make build        # bin/weir
```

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
| `weir serve -config weir.toml` | serves the admin and model APIs together, using live configuration (default) |
| `weir control -config weir.toml` | serves the admin and member APIs, runs maintenance and publishes gateway releases |
| `weir gateway -config weir.toml` | serves inference from published releases, without admin or member endpoints |
| `weir check -config weir.toml` | validates the configuration and the key of `secrets`, asks ward whether each key in `ward.secret_keys` is its app's and only reads, if there are any, and exits. It connects to nothing else. While ward does not answer it fails, and says that the keys are not known |
| `weir migrate` | applies the database schema, weir's and the budget tables; `serve` and `control` do it too unless `migrate = false` |
| `weir user delete APP [ID...] [-yes]` | finds the members whose ward user was deleted without weir hearing of it, and with `-yes` turns them off; see [Members and ward](#members-and-ward) |
| `weir keygen` | prints a new key for `secrets.key` |
| `weir admin bootstrap [-name ops] [-email ...]` | creates the first admin member and an admin key, straight in the database; refuses when an admin exists |
| `weir admin <resource> <command>` | manages weir over the admin API; `weir admin help` lists the resources |
| `weir usage [-by model] [-from 2026-12-01] [-session ID] [-all]` | shows spending: your own, or everyone's with an admin key; `-by session` totals each client session, `-session` keeps one; audio tokens, seconds and characters appear when any group has speech, image tokens and images when any has images |
| `weir usage -end-users [-by day] [-end-user ID]` | shows what your application's [end users](#end-users) used, with the application's own key: by end user in pages (`-limit`, `-after`), day or model; an admin key names the application, `-application editor -by end_user` |
| `weir me [keys [create [data] \| revoke ID] \| budgets]` | shows who you are, your keys and budgets; with a ward token, makes your own keys, for admins and the members of `ward.self_service_apps`, and revokes them |
| `weir connect claude-code\|codex [-undo]` | points a coding tool at weir |
| `weir version` | prints the version |

`weir admin` refuses arguments and flags that a command does not use. Its lists come in pages: `-limit` sets the page size, `-after` continues from the cursor a page printed, and `-all` fetches every page. `-o table|json` picks the output of `weir admin` and `weir usage`: tables on a terminal, JSON otherwise.

Commands that call the API read `WEIR_SERVER` (default `http://localhost:8080`) and `WEIR_KEY`, or `-server` and `-key`. When ward signs members in, `WEIR_TOKEN` or `-token` passes a ward access token instead of a key. Bodies are `-data JSON`, `-f file` (`-` for standard input) or `field=value` pairs whose values are parsed as JSON when they can be, so `rpm=60` is a number and `allowed=["claude-*"]` a list.

## Separate control and gateway processes

`serve` needs no release. It continues to apply edits on reload. To stage routing changes, point Deck and the admin CLI at `control` and send client inference to one or more `gateway` processes. A `serve` instance can also administer these gateways, but its own forwarding always uses the draft. Keep it out of the gateway load balancer.

Use the same PostgreSQL schema, sealing keyring and compatible settings for every process. Use separate listener addresses on a shared host and distinct discovery names for the two roles. Start `control` first to run migrations, or run `weir migrate` before starting either process. Gateways skip migrations and resealing. Keep a control process running for maintenance, probes, quota polling and identity events. A control process may contact providers for these jobs and admin tests. The split isolates public HTTP surfaces, not database privileges.

```sh
# In separate terminals with WEIR_DATABASE_URL and WEIR_SECRETS_KEY set
WEIR_LISTEN=127.0.0.1:8080 WEIR_INTERNAL_ADDRESS=127.0.0.1:9902 bin/weir control
WEIR_LISTEN=127.0.0.1:8081 WEIR_INTERNAL_ADDRESS=127.0.0.1:9903 WEIR_GATEWAY_NODE_ID=edge-a bin/weir gateway
```

### Publish or roll back

After configuring providers and routes, use Deck or call the admin-only endpoints below. The first publication enables inference. Check the changed names in `changes.routes` and `changes.providers` against the live draft before posting its opaque `draft` token and current `revision`. Revision zero means nothing has been published yet.

```sh
api="$WEIR_SERVER/weir/v1/admin/gateways"
auth="Authorization: Bearer $WEIR_KEY"
state=$(curl -fsS -H "$auth" "$api")
echo "$state" | jq '{mode,revision,changes,releases,nodes}'
# Once reviewed, publish exactly that draft
curl -fsS -H "$auth" --json "$(echo "$state" | jq '{revision,draft}')" "$api/publish"
# Example after two publications, issue revision 3 from revision 1
curl -fsS -H "$auth" --json '{"revision":2,"source":1}' "$api/rollback"
```

A stale revision or draft returns 409. Rollback copies an earlier release into a new revision and leaves the editable draft untouched. The API lists the latest 50 releases. A `source` of zero identifies a publication. A positive value names the original revision copied by a rollback. Each write returns `{"ok":true}` after the database commit. It can take another reload and heartbeat for all nodes to acknowledge the revision. Compare each node's `revision`, `error` and `reason` with the desired state. The audit log records `publish` and `rollback` on `gateway_release`.

Releases capture routes and, for each provider, its model list, rewrites, web search settings and connection: preset, endpoints, headers, options and proxy. Gateways reach a provider as it was published, so an edit of a provider or of its pool proxy waits for the next publication, and a rollback restores the earlier connection. The connection may hold secrets, so weir stores it sealed with `secrets.key`, and no API shows it. The rest of the snapshot is stored plain: keep secret values out of route descriptions and rewrite rules. Deleting a provider takes effect at once, and a rollback to a release that has it returns 409.

A credential goes only to an address its provider had together with it, live or published, where the address is the preset, endpoints, options and proxy. So after an unpublished edit of the address, gateways go on sending the credentials from before the edit to the published address. A secret entered after the edit belongs to the new address: gateways leave that credential out and report it until you publish. To move a provider to another address and another key without an interruption, add a separate provider and publish the new target before removing the old one. A rollback that would leave a provider without a usable credential for this reason returns 409.

Releases made before v0.41.0 hold no connection. Gateways still leave out a provider that was redirected since such a release, and a rollback to it then returns 409. Publish once after upgrading.

A release has a schema version, and each node reports the newest one it reads as `release_schema`. Publishing returns 409 and names the nodes while an online node cannot read the release; a node from before v0.41.0 counts as reading the first schema. To upgrade, start the new control process first, which migrates the database, then replace the gateways, then publish. A gateway that meets a newer schema keeps its last good release and says so in `reason`.

Credential rotation, the password of a pool proxy that stays at its published address, disablement, current route safety policy assignments, membership and access limits stay live. A rollback cannot restore a revoked API key or a retired provider secret. Use an access change for revocation. Editing a route alone stages a change until publication. Reloads use PostgreSQL notifications and the configured refresh interval.

### Drain and resume

```sh
curl -fsS -H "$auth" --json '{"id":"edge-a","draining":true}' "$api/drain"
curl -fsS -H "$auth" "$api" | jq '.nodes'
# Once the node should accept traffic again
curl -fsS -H "$auth" --json '{"id":"edge-a","draining":false}' "$api/drain"
```

Use a unique stable `gateway.node_id` per replica, especially with ephemeral hostnames. A gateway renews its exclusive lease every two seconds. The same name can be reused after a clean exit or 15 seconds without a heartbeat. A duplicate live owner fails startup. The desired drain survives restarts under the same name. Only online nodes can be changed. The list shows nodes seen within a day. The audit log records `drain` and `resume` on `gateway_node`.

Wait for an online node to report `draining=true`, `applied_drain=true` and `inflight=0` before stopping it. Existing requests can finish. While drained, before the first publication, or 15 seconds after its last heartbeat, the gateway returns 503 for new requests and for internal `/readyz`. After losing contact with the database that long it also tries a reload before it reopens. A gateway that cannot load its configuration when it starts exits.

A failed reload does not stop a gateway: it serves its last good configuration, reports `error=true` with the `reason`, logs the failure and tries again after 1 second, then at growing intervals up to a minute. Each request still checks its key, member and application in the database, so a revoked key stops as usual. What a reload brings does not arrive meanwhile, such as a disabled provider or credential, a content policy or a grant of MCP tools: drain the node if such a change cannot wait. A partially usable configuration also reports `error=true`, while healthy targets continue serving. `requests` counts HTTP requests admitted by this process since startup, including requests subsequently rejected by authentication. Use the usage ledger for billing.

All instances share PostgreSQL key RPM and TPM counters, caller and credential concurrency slots, credential pacing, persisted cooldowns and budget holds. TPM counts completed usage. In-flight requests can exceed that limit and rate counter read errors allow admission. Queue depth, latency observations and local caches are per process. Automatic sticky sessions can be shared with `gateway.share_sessions`. The control process's local queue does not aggregate gateway queues.

## Web console

[Deck](https://github.com/luminyra/deck) serves the gateway pages at `#/weir` in English and Chinese. Set `WEIR_SERVER` in Deck to weir's service root and enable [Ward](#members-and-ward) on weir. For a shared operator app, include its ID in both `ward.apps` and `ward.admin_only_apps` so that only administrators get access. For a dedicated member app, set `WEIR_APP` on Deck to its ID, and name the app in `ward.self_service_apps` if its members make keys for themselves.

Deck uses Ward access tokens. weir has no sign-in with a password and no sessions of its own: without ward, use an admin key with the CLI and the admin API. Keep using scoped keys for model API calls.

Administrators see an overview of the last 7, 30 or 90 days with requests, cost, failures and median duration, what needs doing, a flow of requests from applications through routes to the providers that served them, and the busiest routes; usage by any dimension charted by day, with trends of failures, cost, latency and the cache and the recent requests; providers and their credential pools, quotas, traffic and test requests, routes with their live status and traffic, capacity and routing events, the built-in models and your prices, members, keys, applications, projects, budgets, content policies, MCP servers with their grants and calls, alert endpoints and the audit log. Members of an app open to non-administrators can see their own keys, budgets and usage at `#/weir/me`, and make keys for themselves when the app is one of `ward.self_service_apps`.

Deck calls the [admin API](#admin-api) with the Ward token in the `Authorization` header. For direct cross-origin calls, add Deck's origin to `admin.cors_origins`. See [Deck deployment](https://github.com/luminyra/deck#deploy) for the same-origin proxy. API keys work with other clients of the admin API.

## Configuration

The file holds how weir runs; members, keys, providers, routes, model prices and budgets live in the database. `-config` or `WEIR_CONFIG` names the file, and every key can also be set by a `WEIR_` variable: `WEIR_DATABASE_URL`, `WEIR_SECRETS_KEY`, `WEIR_GATEWAY_MAX_ATTEMPTS` and so on. `weir serve -h` lists them. The file is [TOML](https://toml.io) and unknown keys are errors. Durations are strings such as `"500ms"`, `"10s"` or `"5m"`, and prices are decimal strings such as `"3"` or `"0.075"`. [examples/weir.toml](examples/weir.toml) is a starting point.

| Key | Default | Meaning |
| --- | --- | --- |
| `listen` | `:8080` | public HTTP listener for the selected process role |
| `gateway.node_id` | `hostname@listen` | stable standalone gateway name, up to 128 printable ASCII characters without spaces |
| `trusted_proxies` | none | CIDR prefixes of the reverse proxies in front of weir, such as `["10.0.0.0/8"]`; a request from one is attributed to the rightmost `X-Forwarded-For` address outside them, for the usage log's `client_ip` and the access log |
| `admin.cors_origins` | none | origins of web pages, such as the [web console](#web-console)'s, that may call the admin API |
| `internal.address` | `127.0.0.1:9902` | `/livez`, `/readyz` and `/metrics`; `internal.disabled` turns it off |
| `database.url` | required | PostgreSQL connection URL; `database.password` adds the password to it; pool sizes as in cask |
| `migrate` | `true` | apply the schema at startup |
| `secrets.key` / `secrets.key_file` | required | base64 32-byte key that seals provider credentials and alert webhooks (AES-256-GCM) |
| `secrets.key_id` | `1` | the current key's ID, written into each sealed value |
| `secrets.previous` | | older keys by ID; values they sealed open and are sealed again with the current key at startup |
| `gateway.max_attempts` | `3` | most targets one request tries |
| `gateway.default_max_tokens` | `8192` | output limit for an upstream that requires one when the request sets none and the model's output limit is unknown, which budgets then reserve |
| `gateway.max_output_tokens` | `32768` | the most output tokens weir asks for on a request's behalf, from the model's known output limit, when the request sets none and the upstream requires a limit or a [budget](#budgets) applies |
| `gateway.stream_idle_timeout` | `3m` | maximum idle interval between upstream body reads for both streaming and non-streaming calls, and deadline per downstream stream write or flush |
| `gateway.default_rpm` | `0` | requests per minute per key when the key sets none; `0` is no limit |
| `gateway.default_tpm` | `0` | tokens per minute per key when the key sets none; `0` is no limit (see [Rate limits](#rate-limits)) |
| `gateway.auto_cache` | `true` | mark prompt cache breakpoints on Anthropic requests that have none (see [Prompt cache breakpoints](#prompt-cache-breakpoints)) |
| `gateway.overload_cooldown` | `10s` | how long a target that answered 503 or 529 is skipped |
| `gateway.rate_limit_cooldown` | `30s` | how long a rate-limited target is skipped when the provider does not say |
| `gateway.max_cooldown` | `10m` | the longest cooldown |
| `gateway.allow_direct` | `false` | let every key call `provider/model` directly; admin keys always may |
| `gateway.hosted_tools` | none | hosted tools clients may use though weir has no price for them, such as `["code_interpreter"]` (see [Unpriced features](#unpriced-features)) |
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
| `usage.durable_connections` | `8` | database connections of an instance that store the usage of [applications that charge for it](#charging-your-users), besides those of `database.max_open_conns` and one more that keeps them |
| `usage.linger_timeout` | `30s` | longest a charging application's answer is read on for its usage after its client left; `0` estimates it at once |
| `usage.linger_limit` | `100` | answers read on at once for one charging application on an instance; the others are estimated |
| `usage.linger_limit_per_user` | `5` | of those, the answers of one [end user](#end-users), or of one key when its requests name none |
| `usage.unseen_tokens_per_second` | `100` | speed at which [reasoning nobody saw](#charging-your-users) is guessed in an estimate, for a target whose speed the instance has not measured |
| `usage.unseen_token_limit` | `10000` | most tokens one estimate adds for that; `0` adds none |
| `pricing.catalog_file` | | JSON array of toll catalog entries; reloads |
| `pricing.litellm_file` | | a copy of LiteLLM's `model_prices_and_context_window.json`, the last price list; reloads |
| `pricing.cny_per_usd` | `6.68` | yuan per US dollar that converts the built-in prices of vendors billing in yuan; set it to your books' rate; reloads |
| `pricing.fallback` | | a price, `rates` in dollars per million by meter, for models no source prices; reloads |
| `alerts.thresholds` | `[80, 100]` | percentages of a budget limit that alert, once per window |
| `alerts.key_expiry_warning` | `168h` | how long before a key expires it alerts; `0` never |
| `alerts.quota_threshold` | `90` | percentage of a provider's allowance window whose use alerts, once per window and renewal; `0` never |
| `alerts.allow_private_networks` | `false` | let alert webhooks reach private, loopback and link-local addresses |
| `alerts.enabled` | `false` | send alerts; when off nothing is sent and the endpoints are not checked |
| `alerts.endpoints` | | webhooks besides those the admin API manages: `enabled`, `name`, `url`, `format`, `secret`, `events`; an endpoint is sent nothing, and its fields are not checked, until `enabled = true` |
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
| `safety.moderation.enabled` | `false` | let content policies ask a moderation endpoint about requests (see [Moderation endpoint](#moderation-endpoint)); when off nothing is sent and the other keys are not checked |
| `safety.moderation.url`, `key`, `model`, `timeout` | OpenAI's, none, `omni-moderation-latest`, `5s` | the endpoint's whole URL, its bearer token, the model to name, and the time all calls about one request may take |
| `safety.moderation.on_failure` | required when enabled | `closed` refuses a request the endpoint gives no verdict on, `open` lets it pass |
| `mcp.enabled` | `false` | serve `/mcp` and let weir call the registered MCP servers (see [MCP gateway](#mcp-gateway)); when off none is called and the other keys are not checked |
| `mcp.allow_private_networks` | `false` | let MCP servers lie on private, loopback and link-local addresses and use plain HTTP |
| `mcp.timeout`, `mcp.max_result_bytes` | `1m`, `8 MiB` | time one tool call may take, at most `10m`, and the largest answer taken, at most 64 MiB, unless the server sets its own |
| `mcp.tools_ttl` | `5m` | how long a server's list of tools is reused |
| `mcp.log_retention` | `720h` | how long the log of tool calls is kept; `0` keeps it forever |
| `proxy.check_interval` | `30s` | how often the instance holding the proxy check lease tests each pool proxy; at least `5s` (see [Proxies](#proxies)) |
| `ward.issuer` | | ward's issuer URL; set, ward signs weir's members in (see [Members and ward](#members-and-ward)); empty runs weir standalone |
| `ward.apps` | | the ward apps whose access tokens weir takes, the `aud` of the tokens |
| `ward.console_app` | the first of `ward.apps` | the ward app advertised by `GET /weir/v1/auth/methods` |
| `ward.admin_roles` | `[weir.admin]` | ward app roles that make a user a weir admin |
| `ward.usage_roles` | `[weir.usage.read]` | ward app roles that only read the usage of [their own application](#usage-of-an-application) |
| `ward.member_roles` | | ward app roles a user needs at all; empty lets every user of `ward.apps` in as a member |
| `ward.admin_only_apps` | | those of `ward.apps` that let in nobody without one of `ward.admin_roles`, such as [an app that several services share](#an-app-shared-by-several-services) |
| `ward.self_service_apps` | | those of `ward.apps` whose members make model keys for themselves, for what weir pays; empty leaves it to admins (see [Members and ward](#members-and-ward)) |
| `ward.check_interval` | `5m` | how often weir reads the roles and the state of admins and machines from `ward.address`; `0` never, else at least `10s` |
| `ward.jwks_url` | `<issuer>/.well-known/jwks.json` | where ward's keys are read, such as ward's address inside the cluster when its public URL is not reachable from weir; a plain `http` URL whose host is not a loopback address needs `ward.jwks.allow_http` |
| `ward.jwks`, `ward.leeway` | as in seal, `30s` | the cache of ward's keys (`ttl`, `min_refresh`, `max_stale`, `allow_http`), and the clock skew allowed |
| `ward.address`, `ward.secret_keys`, `ward.insecure` | | ward's gRPC address (`host:port`, or `disc:///ward` with `discovery`) and the secret keys that only read, `rk_`, by app ID. weir does not start with a full key, `sk_`, which could give a user of the app any role, and `weir check` names the app that has one, or that has the key of another app. With the keys weir checks the ward apps that applications link to, and every `ward.check_interval` its admins and machines; `insecure` calls ward without TLS. The calls carry the trace, have a 5s deadline, retry idempotent methods and stop for a while when ward keeps failing |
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

### Codex with ChatGPT sign-in

Use the official Codex client to sign in with ChatGPT. It completes OAuth and
refreshes its credential. Weir verifies a separate key on each request and
forwards the developer's credential and optional ChatGPT account ID only to
the official Codex backend. The credential is used for that request and
does not enter a provider's stored credential pool. See [Connect to a
gateway](https://learn.chatgpt.com/docs/enterprise/connect-to-a-gateway#sign-in-with-chatgpt-through-a-gateway).

1. Create a provider with the `codex` preset and a chat route whose name and
   target model are the exact model ID available to the signed-in Codex client.
   For example, if the client's catalog includes `gpt-6-sol`:

   ```sh
   weir admin providers create name=codex preset=codex
   weir admin routes create -data '{"name":"gpt-6-sol","targets":[{"provider":"codex","model":"gpt-6-sol"}]}'
   ```

2. Grant the client's Weir key access to that route and provider. Set
   `WEIR_API_KEY` in the environment of the Codex client to the Weir key.
   Merge these provider settings into the client's `config.toml`, using your
   Weir host and available model:

   ```toml
   model = "gpt-6-sol"
   model_provider = "weir-codex"

   [model_providers.weir-codex]
   name = "Weir Codex"
   base_url = "https://weir.example.com/v1/codex"
   model_catalog_url = "https://weir.example.com/v1/codex/models"
   wire_api = "responses"
   requires_openai_auth = true
   env_http_headers = { "X-Weir-Key" = "WEIR_API_KEY" }
   ```

3. Run `codex login` and complete the ChatGPT sign-in, then open Codex with
   the configured model. The catalog lists models available both to the
   signed-in account and to the Weir key.

This path supports HTTP Responses streaming. Normal model APIs keep their
provider credentials. A ChatGPT login failure or usage limit applies to that
request and leaves other callers' access available.

### Linking a ChatGPT plan in the browser

For a personal self-hosted instance, enable `gateway.chatgpt_plan = true`
and create a provider with the **ChatGPT Plan (browser authorization)**
preset. In its detail page choose **Link ChatGPT account**, generate the
authorization link, and open it. After approving in ChatGPT, paste the
complete `http://127.0.0.1:1455/auth/callback?…` address into the Weir form,
even if the browser cannot load the local page. Finish the flow within ten
minutes on the replica that generated the link.

Create a chat route pointing to that provider. Use your own member's Weir
key at `/v1/chatgpt/responses` with `stream: true`. Weir uses the linked
account only for keys owned by the member who authorized it, keeps its
tokens in the sealed credential store and renews them server-side, one
refresh at a time per account in each instance. When OpenAI refuses the
refresh (400, 401 or 403), weir turns the credential off; link the account
again then. Weir sends these requests to the official Responses API with `store: false`.
If several linked accounts can serve a route, select one with
`X-Weir-Account: provider:label`.
There is no fallback from this endpoint to an API key billed to another
account. Use ChatGPT settings to revoke the application's authorization
when disconnecting it.

### Linking a Claude organization in the browser

The **Claude OAuth (linked billing)** preset uses [Claude Platform OAuth](https://platform.claude.com/docs/en/manage-claude/oauth-apps/linked-billing/credential-for-each-customer) for organization API billing. Personal Claude subscription credits are separate. For API keys use the Anthropic preset.

1. Register a confidential Claude Platform OAuth app for Linked billing with offline access and a default workspace. Register `http://127.0.0.1:1456/claude/callback`. Create one Claude user profile per billed organization. During testing, add the approving user to the app's test users.
2. Configure `WEIR_GATEWAY_CLAUDE_CLIENT_ID` and `WEIR_GATEWAY_CLAUDE_CLIENT_SECRET` on the server and restart it. Keep the secret out of the web configuration.
3. Create the provider, select **Link Claude organization**, enter the Claude user profile ID (`uprof_…`) and generate the link. Approve as a Claude organization admin or billing user. Paste the full loopback URL from the address bar even if the browser cannot load it. Complete on the same Weir instance within ten minutes.
4. Create a chat route to the provider. Use a key of the authorizing Weir member with `GET /v1/claude/models` and `POST /v1/claude/messages`. Select `X-Weir-Account: provider:label` if multiple accounts qualify. These endpoints only use linked Claude credentials. Weir seals and rotates the tokens; when Claude refuses a refresh (400, 401 or 403), weir turns the credential off until the organization is linked again. Removing the local credential stops its use in Weir. Revoke the connection in Claude to end the grant.

### Linking a Grok subscription by device sign-in

The **Grok subscription (device authorization)** preset (`grok-oauth`) calls a SuperGrok or X Premium+ subscription through the Grok CLI's chat proxy (`cli-chat-proxy.grok.com`) instead of a pay-as-you-go `api.x.ai` key. It signs in with xAI's OAuth device authorization as the Grok CLI does; xAI does not document this for other clients, may change it, and may refuse an account its tier does not allow (403). For API keys use the `xai` preset.

1. Create the provider with the preset, and a proxy if the server cannot reach xAI directly: the sign-in, the token refreshes and the requests all leave through the provider's egress.
2. Choose **Link Grok account** in its detail page (or run `weir admin providers link <provider> label=… max_concurrency=… min_interval_ms=…`), open the link, sign in to xAI and approve. weir asks xAI until the approval lands and adds the credential; finish on the same instance within the code's lifetime.
3. Route to the provider like any other: the credential is shared, so every key the route admits uses it, with the credential's pacing, and the provider tests and serves Chat, Responses and Responses web search (`xai`). weir seals the grant, refreshes its access token ahead of expiry under a row lock (xAI rotates the refresh token), and turns the credential off when xAI refuses the refresh; link the account again then. A provider's own `headers` override the Grok CLI headers weir sends, such as a newer `x-grok-client-version`.

### Model endpoints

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
| `POST /v1/decisions` | OpenAI's [Decisions API](#decisions), for chat routes whose providers have a `decisions` endpoint |
| `POST /v1/audio/transcriptions`, `POST /v1/audio/translations` | OpenAI speech-to-text, a multipart upload, for `transcription` routes |
| `POST /v1/audio/speech` | OpenAI text-to-speech, for `speech` routes |
| `POST /v1/images/generations`, `POST /v1/images/edits` | OpenAI [image generation and edits](#images), for `image` routes |
| `GET /v1/models`, `GET /v1beta/models` | the chat routes the key may use, in OpenAI, Anthropic (with `Anthropic-Version`) or Gemini form |

A key goes in `Authorization: Bearer`, `x-api-key` or `x-goog-api-key`, or, on Gemini's `/v1beta/` paths only, `?key=`, so each SDK works unchanged; elsewhere a key in the URL is ignored, since proxies and access logs record URLs. Errors, weir's own included, come in the API the client called.

The `model` a client sends names a route, or `provider/model` for direct access. A key's `allowed` list (patterns such as `claude-*`) limits the routes it may use.

When the client's API and the provider's match, the body passes through with only the model replaced, unless it asks for something weir [cannot price](#unpriced-features), and the response and stream name the route the client asked for; otherwise loom translates the request, the response and the stream. A Responses request that continues a stored response (`previous_response_id`) needs a provider that speaks the Responses API. Requests nested deeper than 200 levels get a 400.

### Embeddings and rerank

A route has a `kind`: `chat` (the default), `embedding` or `rerank`. Chat routes serve the generation and token counting APIs and are listed by `/v1/models`; an `embedding` route serves only `/v1/embeddings` and a `rerank` route only `/v1/rerank`. Asking an API for a route of another kind is a 404, in the OpenAI error shape like every error of these two APIs. A direct `provider/model` takes the kind of the API called.

```sh
weir admin routes create -data '{"name":"embed","kind":"embedding","targets":[{"provider":"openai","model":"text-embedding-3-small"},{"provider":"voyage","model":"voyage-3.5"}]}'
weir admin routes create -data '{"name":"rerank","kind":"rerank","targets":[{"provider":"jina","model":"jina-reranker-v2-base-multilingual"}]}'
```

Both are passed through: weir replaces `model` with the target's model and returns the provider's answer, or its last error, as the provider sent it; there is no translation. Embeddings go to a provider's `openai` endpoint at `/embeddings` (`/v1/embeddings` or the deployment's URL on Azure OpenAI), so an `embedding` route's providers need one. Rerank goes to a provider's `rerank` endpoint at `/rerank`; the body is `model`, `query`, `documents`, `top_n` and `return_documents`. weir sends the number of results as `top_k` to a provider of the `voyage` preset and as `top_n` to the others, whichever the client used. The `siliconflow`, `voyage`, `jina` and `cohere` presets have a rerank endpoint; set `endpoints.rerank` for another provider.

Keys' `allowed` lists, routing, failover, cooldowns, budgets and the usage log work as for chat. Only input tokens are priced: weir reads them from the answer's `usage.prompt_tokens`, `usage.total_tokens`, `meta.tokens.input_tokens` or `meta.billed_units.input_tokens`, and estimates them from the request as budgets do when the answer has none. A budget reserves the estimated input. Context windows are not checked. The usage log names the client API `embedding` or `rerank`.

Gemini's own embeddings API (`embedContent`) and embeddings on Vertex AI and Bedrock are not supported; Gemini, Anthropic, Vertex AI and Bedrock providers cannot serve `embedding` routes. Cohere's embeddings are not reachable through its preset, which has only the rerank endpoint.

### Decisions

`POST /v1/decisions` passes OpenAI's [Decisions API](https://developers.openai.com/api/docs/guides/decisions) through: predicate, choice and score questions about an input, answered with probabilities. It has no route kind of its own: a chat route serves it, through those of its targets whose provider has a `decisions` endpoint. The `openai` preset has one (`https://api.openai.com/v1`, at `/decisions`); set `endpoints.decisions` for another provider. A route none of whose providers has one answers 400 (`no provider of model "…" serves decision requests`), as an embedding route of providers without an `openai` endpoint does. Cloud platform providers cannot have one.

```sh
weir admin routes create -data '{"name":"decide","targets":[{"provider":"openai","model":"gpt-6-luna"}]}'
curl -s "$WEIR/v1/decisions" -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' -d '{
  "model": "decide", "input": "The parcel arrived broken.",
  "questions": [{"type": "predicate", "name": "complaint", "instructions": "Is this a complaint?"}]}'
```

weir replaces `model` with the target's model and leaves the rest of the body, `input`, `questions`, `prompt_cache_key` and `prompt_cache_options` included, as the client sent it; the answer, `refusal` answers included, comes back as OpenAI sent it with status 200. Upstream errors come in the OpenAI error shape. There is no streaming.

Keys' `allowed` lists, application provider grants, routing, failover, cooldowns, credential concurrency and pacing, provider proxies, budgets and the usage log work as for chat. The usage log names the client and upstream API `decisions`. Of the answer's `usage.input_tokens`, the `input_tokens_details.cached_tokens` count as cache reads and the `cache_write_tokens` as cache writes (the five-minute meter, which prices OpenAI's 30-minute writes on its other APIs too), and the rest as input; there are no output tokens. They are priced at the target model's rates: `gpt-6-luna`'s built-in price has the Decisions API's $0.10 per million input tokens and $0.01 per million cache reads. An answer without usage is estimated from the request, as for embeddings.

The console's provider test sends a one-question decision to a `decisions` endpoint only when that endpoint is chosen. The prober tests a cooling target of a chat route with a chat request, and with a one-question decision when its provider has only a `decisions` endpoint.

### Speech

A `transcription` route serves `POST /v1/audio/transcriptions` and `POST /v1/audio/translations`; a `speech` route serves `POST /v1/audio/speech`. Their providers need an `openai` endpoint: weir sends the request to its `/audio/transcriptions`, `/audio/translations` or `/audio/speech` (the `/v1/audio/...` or deployment URLs on Azure OpenAI) with the target's model, and returns the provider's answer, or its last error, as the provider sent it. Bailian has an API of its own, which weir translates to, see [below](#speech-recognition-on-bailian).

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

Seconds are rounded to the nearest second, and to one for any shorter audio, as OpenAI bills them. weir measures audio by reading its container, without decoding: WAV, MP3, AAC in ADTS, MP4 and M4A (fragmented ones too), FLAC, Ogg (Opus, Vorbis, FLAC) and WebM or Matroska, the last from its `Duration` or, as browsers' recorders leave it out, from its last block. Raw PCM speech (`response_format: "pcm"`) is taken as 24 kHz 16-bit mono, as OpenAI sends it, or at the request's `sample_rate` when that is lower; a higher `sample_rate` still bills at 24 kHz, so a client cannot shrink the measured seconds by naming a large one. Since the client writes an upload's container, a transcription billed by its file's duration bills at least what the file's size plays at the highest bitrate of its kind, 48 kHz 16-bit stereo (192 kB/s) for WAV and FLAC and 512 kbit/s for compressed formats: a forged WAV byte rate or MP4 duration cannot bill less, while real recordings, which stay under those rates, bill their own duration. A file weir cannot measure counts as 16 kbit/s compressed voice, which errs on the long side for voice and short for uncompressed audio.

Price a speech model by one of these: `audio_seconds` for Whisper (`toll.PerMinute` turns $0.006 a minute into a rate), `input_characters` for `tts-1`, or tokens for the GPT models, as LiteLLM's catalog does (`input_cost_per_second`, `input_cost_per_character`, `input_cost_per_audio_token`, `output_cost_per_audio_token`). Since a request is metered by tokens or by duration, never both, a price may carry both kinds of rate: a GPT transcription model with a per-second rate is priced even when it answers in `text`, which reports no tokens. A request whose meters have no rate is logged `unpriced`; the characters and seconds of speech count as one, priced when either is. Budgets reserve a generous estimate: the measured duration at 25 audio tokens and 10 text tokens a second for a transcription, and for speech its characters at two a second.

Speech goes only to OpenAI-compatible endpoints, and transcriptions to Bailian's as well. OpenAI, Azure OpenAI, Groq, Mistral (transcription) and SiliconFlow serve these paths; set `endpoints.openai` for another provider. Gemini's audio, which takes audio in a generation request and returns speech as base64 PCM, and the Realtime APIs are not supported, nor are Vertex AI and Bedrock.

#### Speech recognition on Bailian

Alibaba Cloud Bailian has no `/audio/transcriptions`. For a provider of the preset `bailian`, weir turns a transcription into a request to [DashScope's Qwen-Audio-ASR API](https://help.aliyun.com/zh/model-studio/qwen-audio-asr-http-api) and its answer into OpenAI's, so clients call `POST /v1/audio/transcriptions` as for any other provider:

```sh
weir admin providers create name=bailian preset=bailian credential="$DASHSCOPE_API_KEY"
weir admin routes create -data '{"name":"stt","kind":"transcription","targets":[{"provider":"bailian","model":"qwen-audio-4-asr","priority":1},{"provider":"bailian","model":"qwen-audio-3.1-asr-flash"}]}'
```

The request goes to `/api/v1/services/aigc/multimodal-generation/generation` on the host of the provider's `openai` endpoint. To use a workspace's own host, set `endpoints.openai` to `https://WORKSPACE_ID.cn-beijing.maas.aliyuncs.com/compatible-mode/v1`. An `openai` endpoint whose path is neither `/compatible-mode/...` nor `/api/v1` is taken for an OpenAI-compatible relay and gets OpenAI's request.

| OpenAI's field | At Bailian |
| --- | --- |
| `file` | the audio in base64. Its format is read from the file itself, or else from its name or content type |
| `language` | `language_hints`, when Bailian knows the language |
| `prompt` | a message of context before the audio, of which Bailian reads 400 characters |
| `response_format` | `json`, the default, or `text` |
| others, such as `temperature` | left out |

Rewrite rules see OpenAI's fields, before the translation. A target of Bailian cannot take another `response_format`, `stream=true` or a file in an unknown format (400), nor a file over about 7.5 MiB, as the request with its base64 may have 10 MiB, or a recording over 5 minutes (413). weir then tries the route's other targets and answers with that status when none is left. Bailian has no translations: `/v1/audio/translations` skips its targets. Its errors come in OpenAI's shape, an account in arrears as a 402.

`audio_seconds` in the usage log is the `usage.duration` Bailian reports. `qwen-audio-4-asr` is charged by it, and `qwen-audio-3.1-asr-flash` by its tokens, `audio_input_tokens` and `output_tokens`; both have built-in prices, those of the Beijing region.

### Images

An `image` route serves `POST /v1/images/generations` and `POST /v1/images/edits`. weir passes the request through to the target's `openai` endpoint with only the model replaced, and returns the provider's answer, or its last error, as the provider sent it. Vendors' own members, such as `background` or `watermark`, pass through.

```sh
weir admin routes create -data '{"name":"draw","kind":"image","targets":[{"provider":"openai","model":"gpt-image-2.6-sunburst"}]}'
curl $WEIR/v1/images/generations -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' -d '{"model":"draw","prompt":"a red kite over a harbour","size":"1024x1024"}'
curl $WEIR/v1/images/edits -H "Authorization: Bearer $KEY" -F model=draw -F prompt='make the kite blue' -F 'image[]=@kite.png'
```

An edit is a `multipart/form-data` upload of up to 17 files (16 images and a mask), kept in memory or a temporary file and sent again on a failover as a transcription's file is, or a JSON body. Vendors offer different image APIs, and weir asks a target only for what its preset's vendor documents:

| Preset | Generations | Edits, multipart | Edits, JSON |
| --- | --- | --- | --- |
| `openai` | yes | yes | yes |
| `azure-openai` | yes | yes | no |
| `xai` | yes | no | yes |
| `bailian`, `volcengine` | yes, with an `image` member to edit | no | no |
| `zhipu`, `siliconflow` | yes | no | no |
| `openai-compatible`, or no preset | yes | yes | yes |

A request no target can serve is answered with 400. SiliconFlow gets `size` as its `image_size`, and its answer's `images` are returned as OpenAI's `data` as well. The other presets have no OpenAI-compatible image API that weir could verify; reach one through an `openai-compatible` provider.

With `"stream": true` a provider that streams answers with server-sent events, partial images (`partial_images`) included, which weir relays as they come. Failover happens only before the first byte reaches the client. Rewrite rules, `allowed` lists, routing, cooldowns, budgets, rate and concurrency limits (image tokens count toward `tpm`) and the usage log work as for speech; the usage log names the client API `image_generation` or `image_edit`.

Vendors bill images by the token or by the image. Price a model by one of these, in dollars per million units:

| Meter | Counts |
| --- | --- |
| `image_output_tokens`, else `output_images` | the image tokens of the answer's `usage`, or the images generated: the vendor's own count, else the entries of `data` without an `error`, or the completed images of a stream |
| `image_input_tokens`, else `images` | the image tokens of the prompt, or the images sent, without the mask |
| `input_tokens`, `output_tokens` | text tokens |

A price with rates for both uses the tokens when the provider reports them. A price per image needs no token rates. Image tokens whose price has only text rates, as prices synced from LiteLLM do, are charged at the text rate and logged `unpriced`, since vendors charge more for them. OpenAI's current image models have built-in prices. For SVG output OpenAI also bills the model that writes the SVG: weir adds its tokens to the text tokens and charges them at that model's own price, or logs the request `unpriced` without one; a budget does not reserve them. Budgets reserve a generous estimate before the call: the images asked for (`n`, SiliconFlow's `batch_size` or Ark's `max_images`) at one token per 128 pixels of `size`, or 16,384 tokens each without one, and 6,500 tokens per image sent; the request settles at what it used.

The console's provider test and the prober test an image target with the vendor's models list, since a test image costs money; it shows that the endpoint takes the credential, not that the model works.

Limitations: an answer of more than 64 MiB is refused; a client that leaves before the answer is logged with status 499 and no cost, though the vendor may bill the image; vendors' asynchronous image APIs, image variations and video are not supported, nor are Gemini, Vertex AI and Bedrock images.

### Web search

A client asks to search the web once, in its own API, and weir turns the request into the native search of the vendor that serves it, then answers with the sources and citations in one shape. A request asks to search with its API's own tool:

| Client API | Asks with |
| --- | --- |
| Chat Completions | `web_search_options` |
| Responses | a `web_search` (or `web_search_preview`) tool; `tool_choice: "required"` or `{"type":"web_search"}` requires a search |
| Anthropic Messages | a `web_search_20250305` (any `web_search_*`) server tool; a `tool_choice` naming it requires a search |
| Gemini | a `google_search` tool |

or with weir's extension member `weir_web_search`, which every API takes and which weir removes before the request goes upstream:

```json
{"model": "kimi", "messages": [...],
 "weir_web_search": {"force": true, "max_searches": 3, "max_results": 5, "strategy": "max", "freshness": "week",
                     "country": "CN", "city": "Shanghai", "allowed_domains": ["example.com"], "raw": true}}
```

| Member | Means | Where the vendor takes it |
| --- | --- | --- |
| `force` | require a search before the answer | Responses `tool_choice`, Anthropic `tool_choice` (not while thinking, and not on the Claude models that refuse a forced tool: Opus and Sonnet 5.5 and later, Fable and Mythos 5.1 and later; there the model decides, and `require_evidence` rejects an answer without a search), Zhipu `require_search`, DashScope `forced_search`, Qianfan `search_mode: required`, a forced first call to DeepSeek's or Kimi's search function when thinking is off |
| `max_searches` | searches per request, 1–20 | Responses `max_tool_calls`, Anthropic `max_uses`, the loops weir runs (3 by default) |
| `max_results` | results per search, 1–50 | Ark `limit`, Zhipu `count`, Qianfan `top_k`, DeepSeek `count`, Kimi `limit` |
| `strategy` | a vendor's strategy or engine | DashScope `search_strategy`, Zhipu `search_engine`, Spark `search_mode`, TokenHub `search_source` |
| `freshness` | `day`, `week`, `month` or `year` | Zhipu and Qianfan `search_recency_filter` |
| `country`, `region`, `city`, `timezone` | the user's location | Responses and Ark `user_location`, Anthropic `user_location`, Chat `web_search_options.user_location` |
| `allowed_domains`, `blocked_domains` | sites to search or skip | OpenAI `filters`, xAI `filters` (`excluded_domains`), Anthropic, Zhipu and Qianfan domain filters |
| `context_size` | `low`, `medium` or `high` | OpenAI `search_context_size` |
| `raw` | return the vendor's own payloads (also `X-Weir-Web-Search-Raw: 1`) | — |
| `require_evidence` | fail with 502 `web_search_missing` instead of answering when the answer has no search result with a URL; needs `force` and a non-streaming request. The report then names the target model weir sent as `sent_model` | — |
| `accept_direct` | keep the answer when the model gives one without the search `force` asked for, instead of failing with `web_search_missing`; needs `force` and a non-streaming request, and conflicts with `require_evidence` | — |

An option a vendor has no place for is not sent. Because measurement depends on it, a request with `weir_web_search` goes only to providers that search natively: a target that cannot is left out, and when none is left the client gets 400 naming why for each, which the usage log records as the error kind. weir never runs a search of its own for a vendor that has none, and never silently answers without searching: a loop whose model answered without the search that `force` required fails with 502.

**Errors.** These errors carry a machine-readable code in the client API's own error shape, and the member `weir_web_search` in the error object with the code and, for a refusal, each target left out with its reason:

| Code | Status | Means |
| --- | --- | --- |
| `web_search_unsupported` | 400 | the provider has no native search, or its adapter is unknown |
| `web_search_rejected` | 400 | the provider's or route's `web_search` mode is `reject` |
| `web_search_off` | 400 | the mode is `off` and `weir_web_search.force` is true |
| `web_search_stateful` | 400 | a stored Responses conversation, and the adapter speaks another API |
| `web_search_no_endpoint` | 400 | the provider lacks the endpoint its adapter needs, or it cannot serve the model |
| `web_search_missing` | 502 | a loop vendor (`kimi`, `kimi-search`, `deepseek`) answered without the search `force` required and `accept_direct` is not set, or `require_evidence` found no search result with a URL |

```json
{"error": {"message": "no provider of model \"web\" can search the web natively for this request (relay/m: web_search_rejected)",
           "type": "invalid_request_error", "code": "web_search_rejected",
           "weir_web_search": {"code": "web_search_rejected", "targets": [{"provider": "relay", "model": "m", "reason": "web_search_rejected"}]}}}
```

The code is OpenAI's `error.code` for Chat Completions and Responses clients, a `code` member beside the standard `error.type` for Anthropic clients, and the `reason` of a `google.rpc.ErrorInfo` entry in `error.details` for Gemini clients; `weir_web_search` is in the error object of each. A refusal's code is the first of `web_search_rejected`, `web_search_off`, `web_search_stateful` and `web_search_no_endpoint` that a target gave, else `web_search_unsupported`; the 502's `weir_web_search` names the `adapter`.

**Providers.** A provider's `web_search` says how it serves these requests:

```sh
weir admin providers update kimi -data '{"web_search":{"mode":"native"}}'
weir admin providers update qwen -data '{"web_search":{"options":{"search_strategy":"max"}}}'
weir admin providers update relay -data '{"web_search":{"mode":"reject"}}'
weir admin routes update cheap web_search=off
```

`mode` is `native` (the default when the preset or `adapter` names a mechanism), `off` (serve without searching: weir removes the search tool, and refuses a request whose `weir_web_search.force` is true) or `reject` (refuse every request that asks to search). `off` and `reject` also cover the vendors' own ways to ask: `enable_search`, `search_parameters`, `web_search` and Hunyuan's `enable_enhancement` in Chat Completions, their `web_search` tools and Kimi's `$web_search`, and Gemini's `googleSearchRetrieval` and `enterpriseWebSearch`. In the Responses API they cover a search tool in a namespace or in an item of `input` too. With any other mode such a request goes as it came to the endpoint it would go to anyway. Without a mode or an adapter, a request that asks with its API's tool alone goes as loom translates it, and one with `weir_web_search` is refused. A request that asks with its API's tool alone uses a preset's adapter only on the endpoint it would go to anyway; `weir_web_search`, a `mode` or an `adapter` sends it to the adapter's endpoint, such as Zhipu's Chat endpoint for an Anthropic client. `adapter` picks the mechanism, overriding the preset's, and `options` are merged last into the vendor's search settings: the tool of Responses and Anthropic, Chat's `web_search_options`, Zhipu's and Spark's `web_search`, DashScope's `search_options` (with `"api": "text-generation"` for the older models), TokenHub's `web_search_options` (with `"stream": true` for an account that returns sources only in a stream), Qianfan's request, Kimi's builtin function or the search API's request. A route's `web_search` (`native`, `off`, `reject`) overrides the mode of every provider under it. The console shows each provider's mechanism and edits `web_search` with its other settings.

| Preset | Adapter | Upstream | Sources come from |
| --- | --- | --- | --- |
| `openai`, `azure-openai` | `responses` | `/responses` with the `web_search` tool and `include: ["web_search_call.action.sources"]` | `web_search_call` items, `url_citation` annotations |
| `openai` (search models; set `adapter`) | `openai` | Chat `web_search_options` | `url_citation` annotations |
| `volcengine` (Doubao) | `ark` | Ark's `/responses` with the `web_search` tool (needs the 联网内容插件) | `url_citation` annotations |
| `xai`, `grok-oauth` (Grok) | `xai` | `/responses` with the `web_search` tool | `url_citation` annotations |
| `anthropic`, `claude-oauth`, `vertex` (Claude) | `anthropic` | the `web_search_20250305` server tool | `web_search_tool_result` blocks, `web_search_result_location` citations |
| `bailian` (Qwen) | `dashscope` | the native `multimodal-generation` API with `X-DashScope-SSE`, `enable_search` and `search_options` `{enable_source, enable_citation}` | `search_info.search_results`, cited as `[N]` |
| `tokenhub` (Hunyuan) | `tokenhub` | Chat with `web_search_options` `{enable, search_source}` (needs 联网搜索 on the account) | the message's or the deltas' `search_results`, cited as `[N]` |
| `zhipu` (GLM) | `zhipu` | Chat with the `web_search` tool `{search_engine: search_pro, search_result, search_query}` | `web_search`, cited as `[ref_N]` |
| `spark` (iFlytek) | `spark` | Chat with the `web_search` tool (`show_ref_label`; options only before X2.5) | the `ifly_search` plugin content, cited as `[N]` |
| `qianfan` (ERNIE) | `qianfan` | `/ai_search/chat/completions` with `baidu_search_v2` and corner markers | `references`, cited as `^[N]^` |
| `moonshot` (Kimi) | `kimi` | Chat with the builtin `$web_search` function; weir echoes each call back until Kimi answers | the queries Kimi reports; Kimi gives no URLs |
| — (set `adapter`) | `kimi-search` | Chat with a `web_search` function; weir runs each query at Moonshot's `/tools/search_pro` | the search API's `search_results`, cited as `[ref_N]` |
| `deepseek` | `deepseek` | Chat with a `web_search` function; weir runs each query at DeepSeek's `/v1/tools/search` | the search API's `results`, cited as `[ref_N]` |

These reproduce the payloads PeakGEO's measurement sends each vendor; the golden request bodies are in `internal/port/gateway/translate/websearch/testdata`. Gemini's `google_search` is translated by loom without a native adapter.

**Answers.** The citations come back in the client's API, with the code points of their spans:

| Client API | Searches | Citations |
| --- | --- | --- |
| Responses | `web_search_call` items with `action.query` and `action.sources` | `url_citation` annotations on `output_text` |
| Chat Completions | — | `message.annotations` (`delta.annotations` in a stream) of type `url_citation` |
| Anthropic | `server_tool_use` and `web_search_tool_result` blocks | `web_search_result_location` citations on the text blocks, split at the spans |
| Gemini | — | — |

A request with `weir_web_search` or a raw header also gets the report `weir_web_search` as a member of the answer body, or as an event `event: weir_web_search` at the end of a stream (before Chat's `data: [DONE]`):

```json
{"adapter": "zhipu", "model": "glm-5.3", "searches": 1, "queries": [],
 "sources": [{"url": "https://source.example", "title": "官方资料", "snippet": "…", "page_age": "…"}],
 "citations": [{"url": "https://source.example", "title": "官方资料", "start": 4, "end": 11, "text": "[ref_7]"}],
 "raw": {"responses": [{…the vendor's answer…}], "searches": [{…a search API's answer…}]}}
```

`model` is the model that answered as the vendor names it, such as a dated snapshot, or the model weir sent when the vendor's answer names none (DashScope's native API). `start` and `end` count Unicode code points over the answer's text parts joined; a citation the vendor bound to no span has neither. A vendor's marks bind only to the source with that number (`index`, `refer`, `id`, or the `reference_id` weir gives a search API's result); weir never binds a mark by a source's position. `raw` holds each answer of the model as the vendor sent it (each event's data for a stream), and each answer of a search API weir called, up to 8 MiB, with `truncated` beyond.

Vendors that take the standard tool (`responses`, `ark`, `xai`, `anthropic`, `openai`) stream as they answer, translated event by event. The others answer weir whole, in one or several calls, and weir replays the answer to a streaming client as its API's events, so their streams start when the answer is complete. A same-API request without `weir_web_search` to such a vendor's own endpoint passes through as it came, as every request does.

**Usage and prices.** Each search is counted in the usage log's `web_search_calls` (also in `/admin/usage` rows) and priced at the model's `web_search_calls` rate, from Responses' `web_search_call` items, Anthropic's `usage.server_tool_use.web_search_requests`, DashScope's `usage.plugins.search.count`, Gemini's `groundingMetadata`, Kimi's `$web_search` calls, the calls of a loop, or one per answer for vendors that report sources without a count and for OpenAI's search models. Those search for every request, so weir counts and reserves a search also for one without `web_search_options`; it knows them by their names, such as `gpt-5-search-api` and `gpt-4o-search-preview`. A model priced without that rate is recorded `unpriced` when it searched. A budget reserves `max_searches`, or three, searches.

### Content safety

A content policy says what weir looks for in the text of requests and answers and what it does with a match. No policy exists or applies until an admin makes one and assigns it:

```sh
weir admin safety-policies create -data '{
  "name": "customer-data",
  "check_request": true, "check_response": true,
  "word_lists": [{"name": "projects", "action": "block", "words": ["Project Heron", "苍鹭计划"], "allow": ["heron island"]}],
  "detectors": {"email": "mask", "china_id": "mask", "bank_card": "mask", "phone": "log", "api_key": "block"}
}'
weir admin safety-policies test customer-data text='write to jo@example.com'   # what it would do
weir admin apps update editor safety_policy=<policy-id>                        # and null takes it off
weir admin routes update sonnet safety_policy=<policy-id>
```

A request is checked by the policy of its application, the policy of the route it asks for, and those of the [nested routes](#nested-routes) that route can reach. All of them apply, and the strictest action wins. When a policy cannot be loaded or compiled, its requests get status 503 rather than pass unchecked. A policy in use cannot be deleted; `disabled` stops it for everyone it is assigned to.

| Action | Does |
| --- | --- |
| `log` | records the match and changes nothing |
| `mask` | replaces each character of the match with `*` |
| `block` | refuses the request with status 400 and the code `content_blocked` before anything is sent upstream or charged, or withholds the answer |

**Word lists** are matched by [comb](https://github.com/luminyra/comb), which ignores case, full-width forms and the characters people put between letters to dodge a filter. `whole_words` leaves out a match inside a longer word, and `allow` one inside an allowed word. A policy holds up to 16 lists and 10,000 words of up to 64 characters.

**Detectors**: `email`; `phone` (Chinese mobile and landline numbers, North American numbers with separators, international numbers with a plus sign); `china_id` (18 characters with a valid region, birth date and check character); `bank_card` (14 to 19 digits with a valid Luhn digit); `api_key` (keys with a well-known prefix such as `sk-`, `AKIA` or `ghp_`, JSON Web Tokens and PEM private keys). They look at the form only and do not know whether a number is in use.

**What is checked.** In requests: messages, instructions, prompts, tool call arguments and tool results of the text generation APIs, embedding and rerank texts, speech input, and image and transcription prompts. In answers: text, reasoning, refusals and tool call arguments of the text generation APIs. A log-only policy leaves bodies as they came.

**Streams.** weir releases text as soon as no match can still begin in it, so a match split across any number of chunks is found. It holds back the end of the text: a run of characters that may become an address, number or key, an unfinished PEM private key, and as many characters as twice the longest listed word. It never holds more than 16 KiB of one text; a longer candidate is released as it is. Tool call arguments are held until the call is complete and then checked as JSON. Whatever is held is released when its part of the answer ends. When a policy blocks a stream, the text before the match may have been sent already. Nothing held is sent, weir stops reading from the provider, and the stream ends with the client API's error event (`content_blocked`, or `invalid_prompt` in the Responses API, whose event has a fixed set of codes). The HTTP status was already 200.

**Usage.** A refused request costs nothing. A withheld answer is charged, as the provider produced it; when a stream is stopped before the provider reported its usage, weir estimates it from the request and the text received. The usage record's `safety` lists each finding as `policy`, `rule`, `stage`, `action` and `count`, and its error kind is `content_blocked`. The same is logged and counted in `weir_safety_findings_total`. The text that matched is never written to the usage log, the logs, traces, the audit log or error messages.

#### Moderation endpoint

A policy with `"moderation": "log"` or `"block"` also sends the texts of a request to one endpoint in the format of [OpenAI's Moderations API](https://developers.openai.com/api/reference/resources/moderations/methods/create). It needs `[safety.moderation]` with `enabled = true` in the configuration:

```toml
[safety.moderation]
enabled = true
url = "https://api.openai.com/v1/moderations"
key = "..."
model = "omni-moderation-latest"
on_failure = "closed"   # or "open"; there is no default
```

The texts are sent after the policies' masks were applied. An error, a timeout, a redirect or an answer without a verdict on every text counts as a failure. With `closed` a policy that blocks refuses the request with status 503 and the error kind `moderation_unavailable`; with `open` it passes, with a finding whose action is `skipped`. A policy that only logs never refuses a request. weir logs the names of flagged categories, never the text.

#### Limitations

- Each text is checked alone. A match split between two messages or two parts of a message is not found.
- Images, audio, files and other encoded media, token arrays, identifiers, tool names and schemas and the member names of tool arguments are not checked, nor is conversation state that a provider stores and the client refers to by ID. Transcripts and the results of embeddings and image APIs are not checked.
- Reasoning that a provider signed is checked in requests and can block them, but is not masked, because the provider would refuse it. For the same reason a provider may refuse signed reasoning that a mask changed in an answer when the client sends it back.
- Detectors read ASCII digits only. Regular words, spelled-out numbers and paraphrases pass. Policies reduce accidental leaks; they do not stop someone who wants to get around them.
- A stream whose answer is checked is rebuilt from loom's neutral form even when the client and the provider speak the same API, so members only that vendor sends, log probabilities, and choices beyond the first are lost. When a mask changed an answer that is not streamed, its log probabilities are dropped.
- Of the calls through the [MCP gateway](#mcp-gateway), the application's policy checks arguments and results; route policies and moderation do not apply.
- Moderation covers requests only, and adds its latency to each.
- The search report of an answer that is checked has no `raw`.

### Token counting

Non-streaming responses above 64 MiB fail with HTTP 502 and release the reservation. A stream without its protocol terminator records a stream error. Known usage is charged, with unresolved holds left for expiry. Members other than admins receive generic provider errors without provider account details.

Token counting shares the key rate limit and has a ten-second upstream budget. Token counting asks the first available target whose provider counts natively (Anthropic `count_tokens`, Gemini `countTokens`, OpenAI `responses/input_tokens`), preferring the client's API and translating the request otherwise. Only when none can does weir estimate: four bytes a token, with each image or other base64 blob counted as 1,600 tokens instead of its size. `X-Weir-Token-Count: upstream` or `estimate` says which.

## MCP gateway

weir can offer the tools of several [Model Context Protocol](https://modelcontextprotocol.io/specification/2026-07-28) servers at one endpoint, `/mcp`. A client connects with its weir key and sees the tools an admin granted to the key's application; the servers' own credentials stay in weir. The gateway is off by default, and so is each server until it is turned on:

```toml
[mcp]
enabled = true
```

```sh
weir admin mcp-servers create name=docs url=https://mcp.example.com/mcp token="$DOCS_TOKEN"
weir admin mcp-servers refresh docs                 # reads and shows its tools
weir admin mcp-servers grant docs editor search read_page
weir admin mcp-servers enable docs
```

An MCP client is configured with the URL `https://weir.example.com/mcp` and the header `Authorization: Bearer weir_...`. A reverse proxy in front of weir must pass `/mcp` on as well.

**Protocol.** Clients speak Streamable HTTP in revision 2026-07-28, or 2025-11-25, 2025-06-18 or 2025-03-26 with a handshake; `GET` and `DELETE` answer 405, as weir keeps no sessions with clients. weir speaks 2026-07-28 with a server and falls back to the earlier three, holding a session per application when the server opens one. A request that a browser sends from another site's page gets 403.

**Tools.** A tool is called `<server>__<tool>`, so a server's name, up to 32 lower-case letters, digits and hyphens, is part of its interface. A grant names the tools an application may use, or `*` alone for all, those the server adds later included. A tool that is not granted, or whose server is off, answers like one that does not exist. Changes take effect at the next request on every instance. weir reads a server's tools when somebody who may use it first connects, reads them again in the background after `mcp.tools_ttl`, and keeps the last ones while the server fails. It leaves out tools whose name or schema the protocol does not allow and shows why.

**Limits.** Each call counts as one request against the key's requests per minute, and against the server's own `rpm`, which all keys share. A call ends after the server's `timeout_ms` and an answer larger than its `max_result_bytes` is refused; `mcp.timeout` and `mcp.max_result_bytes` are the defaults. A request to `/mcp` is at most 4 MiB. What goes wrong with a call comes back as an error result the model can read. It holds the server's own refusal when there is one, and never an address or a credential.

**Outbound requests.** weir connects to a server only over HTTPS and only to public addresses, checked when it connects, so a name that resolves to a private, loopback or link-local address is refused. `mcp.allow_private_networks` lifts both rules for servers inside your network. Redirects are not followed and the environment's proxy is not used. The token and the headers are sealed in the database like provider credentials, and the API never shows them. Changing a server's URL to another host requires sending them again.

**Content safety.** The application's [content policy](#content-safety) checks the arguments and the text and structured results of each call: it logs, masks or refuses them. The moderation endpoint is not asked.

**Call log.** Each call is logged with its key, member, application, server, tool, outcome, sizes, duration, trace ID, client address and what the content policy found, and kept for `mcp.log_retention`. Arguments are not logged unless the server has `log_arguments`; then they are kept as the content policy left them, up to 16 KiB. Results are never logged. The outcomes are `ok`, `tool_error` (the tool ran and failed), `unknown_tool`, `invalid`, `rate_limited`, `content_blocked`, `upstream_error`, `timeout`, `canceled` and `error`.

### Limitations of the MCP gateway

- A server's address is no secret: the API, the console and the audit log show it whole. Put a credential in `token` or `headers`, not in the URL's query.
- An answer whose stream the server closes to have it resumed later, as revision 2025-11-25 allows, is not resumed and counts as failed.
- Tools only: no resources, prompts, completions, sampling, elicitation, tasks or change notifications. Clients learn of new tools when they list them again.
- Embedded resources and resource links in a result are passed on as text that holds their JSON, and a structured result that is not an object as text.
- A server is reached with one token or fixed headers for everybody; weir does not sign in with OAuth, and the server does not learn who called. The HTTP+SSE transport of revision 2024-11-05 and stdio servers are not supported.
- Budgets, concurrency limits and the usage log cover model calls only.
- weir does not check arguments against a tool's schema; the server does.
- Descriptions and results come from the servers and reach the model as they are. Register servers you trust, and grant tools by name rather than `*` where you do not control what a server adds.
- A client of an earlier revision can cancel a call only through the instance that runs it, and closing its connection does not cancel it.
- Many model APIs limit a tool's name to 64 characters, the server's name included; weir does not shorten names.
- The console lists the tools as the instance it reaches last read them.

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

A provider holds a pool of credentials: API keys of one account or of several, each sealed with its own ID, with a `label`, an optional `weight` (0 to 1000000) and its own `disabled` state. `credential` when creating a provider adds one labelled `default`; `credentials` adds several:

```sh
weir admin providers create -data '{"name":"anthropic","preset":"anthropic","credentials":[{"label":"team-a","secret":"sk-ant-..."},{"label":"team-b","secret":"sk-ant-...","weight":2}]}'
weir admin providers credentials anthropic                      # list, without secrets
weir admin providers credentials anthropic add label=team-c secret=sk-ant-...
weir admin providers credentials anthropic update team-b weight=1 disabled=true
weir admin providers credentials anthropic remove team-c
weir admin providers test anthropic -model claude-sonnet-4-5 -credential team-b
```

Each request picks a target, then one of its provider's enabled credentials by weight; a sticky session keeps both. A rate limit, a refusal or a 403 concerns the credential that got it, so the next attempt may take another credential of the same provider. Updating a provider's `credential` replaces the secret of its only credential (an empty string removes it); a provider with several changes them one at a time. A new secret turns on a credential weir turned off. Secrets are write-only: the API and the audit log show labels, never secrets. A provider with no credential, such as a local Ollama, sends none.

A provider's `models` lists the models it offers, as the admin chose them, such as from the upstream's own list, which `GET /weir/v1/admin/providers/{id}/models/upstream?credential=LABEL` reads with the named or first enabled credential, through the provider's proxy, without saving anything. Routes may still send a provider a model it does not list.

Set `max_concurrency` on a credential to cap client inference across all model routes and weir instances sharing the PostgreSQL schema. For example:

```sh
weir admin providers credentials openai update default max_concurrency=4
```

Zero is unlimited, the default. A full credential is skipped even when a session would prefer it. If the eligible credentials are all busy, weir returns 429 with `Retry-After` and records `credential_concurrency`. Each slot is held until the response body closes, including during streaming. An expired slot from a stopped instance becomes available again within a minute. Native token counting also uses slots and can estimate when the upstream has no capacity.

### Pacing

A vendor that limits requests per second or per minute, rather than in flight, is paced: `min_interval_ms` on a credential is the least time between the starts of two upstream model calls on it, across every weir instance sharing the PostgreSQL schema. A limit of N requests a second is `1000/N`, N a minute `60000/N`:

```sh
weir admin providers credentials ark update default min_interval_ms=1000        # 1 QPS
weir admin providers credentials kimi update default min_interval_ms=20000 search_min_interval_ms=1000
```

Each call takes the next free start in turn: the reservations are kept in PostgreSQL, ordered by a row lock, and timed by the database's clock, so instances' clocks need not agree. Every upstream model call counts: a request, and each further call that a [web search](#web-search) loop makes, Kimi's echoes of its `$web_search` calls and the model calls between the searches of `kimi-search` and `deepseek`. `search_min_interval_ms` paces, apart, the calls weir makes to the vendor's own search API (`/tools/search_pro`, `/v1/tools/search`), for a vendor that limits them on their own; zero leaves them unpaced. Both are zero by default, up to 3,600,000.

The first attempt of a request waits for its credential's next start as long as the route's `queue_wait_ms` allows, counted from its arrival, holding the credential's concurrency slot while it waits; its routing events record the wait (`credential_pace`). When the next start is later, the credential is skipped for another target. If none is left, weir returns 429 with `Retry-After`: `route_queue_timeout` on a route with a queue, `credential_pace` on one without, which never waits. A failover attempt takes a paced credential only when it is free at once. The further calls of a web search loop wait for as long as it takes, until the client gives up. Pacing applies to the requests weir forwards; token counts and probes are not paced. A gateway without PostgreSQL, such as in tests, paces in its own process.

### Price rates and spend caps

A credential's `price_rate` multiplies the model's price for the requests it serves, such as `"0.5"` for an account sold at half price or `"1.2"` for a relay that charges more: the cost weir records in the usage log, settles on budgets and counts against spend caps is the price times the rate, in toll's fixed-point decimals. It is a decimal string above 0 and at most 1000 with at most three decimals; empty, the default, is 1, and `""` in a PATCH resets it. A budget reservation uses the rate of the credential chosen for the first attempt.

`spend_cap` (`{"amount", "window"}`) rests a credential once what it spent in its window reaches `amount` dollars. `window` is `day`, `week` or `month`, calendar windows in `budgets.time_zone`, or a rolling duration such as `5h` or `24h`, as for budgets. A capped credential is skipped (`credential_spend_cap` in the routing events) until its window renews, like a spent quota; when every candidate rests, the client gets a 429 with `Retry-After`. `null` in a PATCH removes the cap.

```sh
weir admin providers credentials relay update team-a price_rate=0.5 spend_cap='{"amount":"20","window":"day"}'
```

What a credential spent is the sum of `cost` in `usage_logs` for its provider and label, which each instance reads every 30 seconds and adds its own requests to as they finish; another instance's requests count once the usage writer has written them and the next sum has read them, so a busy credential may overrun its cap by up to a minute's spending. Renaming a provider or a credential starts its spending again from nothing, since the log keeps the names it had. Credential JSON shows `spent` in the current window when the credential has a cap, and `capped_until` while the cap holds. When a sum finds a credential at its cap, weir sends `credential.spend_capped`, once per renewal.

## Routing and failover

A route's `strategy` says how it chooses among its targets:

| Strategy | Chooses |
| --- | --- |
| `priority` (the default) | the targets of the highest `priority` that can take the request, by `weight` among them |
| `weighted` | by `weight` among all targets |
| `fastest` | the target that answered fastest lately, then its fastest credential |
| `quota` | of the targets and credentials with allowance left, the one whose allowance renews soonest (see [Quotas](#quotas)) |
| `least_loaded` | the target and credential with the lowest share of shared concurrency slots in use |

Within a target, a credential of its provider is chosen by the credentials' weights, or by speed under `fastest` and by quota under `quota`.

Under `least_loaded`, each nested target is ranked by its best eligible credential. Measured credentials with slots free rank first, followed by credentials without a configured cap or a current reading, then credentials at capacity. Equal loads use the lowest recent time to first byte when all tied choices have a fresh sample, then weights. If the load snapshot cannot be read, selection uses weights. Slot acquisition still enforces the configured limit. Session affinity keeps its normal precedence, and `stickiness=off` lets load guide each request.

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

A rule applies to a request when its `models` (upstream model names or patterns with `*`) and `dialects` (`openai`, `responses`, `anthropic`, `gemini` or `rerank`, the API the provider speaks; speech and images are `openai`) match, either one empty matching everything. It changes the body by member paths, names joined with dots such as `thinking.budget_tokens`:

| Member | Does |
| --- | --- |
| `remove` | deletes the members listed |
| `default` | writes members the body does not have, making the objects on the way |
| `set` | writes members, replacing what the body has |
| `cap` | lowers a number above the limit to it; a member the body does not have stays absent |
| `headers` | sets upstream request headers; an empty value removes one |
| `auto_cache` | turns [prompt cache breakpoints](#prompt-cache-breakpoints) on or off |

A rule does `remove`, then `default`, `set` and `cap`. The rules of the route the client asked for apply first, then those of each nested route on the way, then the provider's, so the last word is the provider's. Arrays are replaced whole, not addressed inside. The members weir owns, `model`, `stream` and `stream_options`, cannot be changed, nor can the headers that carry credentials or frame the request; headers that rules set are shown by the admin API, so they must not hold secrets. Rules apply to chat, embedding and rerank requests and to their failover attempts, but not to token counting or probes. Budgets reserve on the request as the rules leave it. A rule may also set what weir [refuses from clients](#unpriced-features), such as OpenRouter's `provider`. A route or a provider has at most 32 rules; the admin API refuses one that changes nothing, a member path that is empty or deeper than 8 names, or a value that is not JSON. The attempt's span counts the rules applied in `weir.rewrite.rules`.

### Vendor members

A request that weir passes to an endpoint of its own API keeps every member as it came, or is refused for one weir [cannot price](#unpriced-features). A request weir translates to another API keeps only what loom translates, but a preset lists the vendor's own top-level members that its endpoints take beyond the standard API, and those go along as the client sent them, unless the translated body already has a member of that name:

| Preset | Members |
| --- | --- |
| `volcengine` | `thinking` |
| `bailian` | `enable_thinking`, `thinking_budget` |
| `zhipu` | `thinking` |

So a Chat Completions request with `"thinking": {"type": "disabled"}` to Doubao keeps it when weir sends it to Ark's Responses API for web search. Other members are dropped in translation, as before; a rewrite rule adds what a provider needs beyond these. `weir admin presets` shows each preset's `passthrough`.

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
| 402 | the account is out of credit, or has no billing for the model: the credential cools down for that model for `max_cooldown`, and `credential.out_of_credit` alerts; next credential or target. While every candidate is so, weir answers 402 itself, without `Retry-After` |
| other 403 | the credential cools down for that model for `max_cooldown`; next credential or target |
| 404 | next target |
| 408, 5xx, a connection that was never made | counted for outlier ejection; next target |
| a connection that broke after the request was sent | counted for outlier ejection; 502 `upstream outcome unknown`, since the upstream may have run it |
| 2xx that breaks off, or cannot be translated, before its first byte reaches the client | counted for outlier ejection; next target |
| 400 or 413 saying the prompt exceeds the context window | the next target with a larger known context window, if one is available; else returned to the client |
| 400 and other 4xx | returned to the client; no failover |

### Waiting for upstream capacity

Set both `queue_limit` (up to 128 requests per gateway replica) and `queue_wait_ms` (up to 600,000 milliseconds, ten minutes) on the client-facing route. Both default to zero. For example:

```sh
weir admin routes update fast strategy=least_loaded queue_limit=16 queue_wait_ms=1200
```

When every usable credential is busy before the first upstream attempt, the request can wait for a concurrency slot. Requests that enter the same route's local queue wait in arrival order, and only its head polls for shared capacity. Requests that find a slot immediately can proceed. The queue keeps the caller's admission slot and reserves a budget only after an upstream slot is found. Client cancellation removes a waiter. A full queue or a wait that times out returns `429` with `Retry-After` and the corresponding reason in recent requests. The same `queue_wait_ms`, counted from the request's arrival, bounds how long a first attempt waits for a [paced credential](#pacing)'s next start.

The capacity dashboard reports queue depth for the instance answering the admin request. Upstream concurrency limits remain shared across replicas. Slot polls keep the candidate set allowed by the routing filters and application grants at request admission. They do not count as upstream attempts.

Token-count requests still return a local estimate when no upstream counter is available.

### Context windows

weir knows a model's context window and output limit from the admin's model settings (`weir admin models update NAME context_window=200000 max_output_tokens=64000`), else from the synced models.dev catalog. Before choosing a target it estimates the request's input tokens as budgets do (see [Budgets](#budgets)) and skips a target whose window the request does not fit: when the input plus the request's `max_tokens` reach 95% of the window. A model whose window is unknown is assumed to fit. When no target fits, weir answers 400 in the client's API, naming the largest window. A provider that still refuses a prompt as too long (Anthropic's `prompt is too long`, OpenAI's `context_length_exceeded`, Bedrock's `Input is too long`) sends the request, before anything reached the client, to a target with a strictly larger known window, if one is available.

When a request sets no output limit and the upstream needs one (the Anthropic API), weir asks for the model's known output limit, at most `gateway.max_output_tokens` and the room the input leaves in the window; for a model whose limit is unknown, `gateway.default_max_tokens`. Under a [budget](#budgets) it also sets a limit where the upstream needs none, for a model that can write more than `gateway.max_output_tokens` and takes a limit that covers its reasoning.

When every credential of every target is cooling down for a rate limit, weir answers 429 with `Retry-After`. Retries draw on a retry budget, so a failing upstream does not multiply the load. Cooldowns are written to PostgreSQL and broadcast with `NOTIFY`, so every instance skips a credential another saw rate limited, and per-key request rates are counted in PostgreSQL with resil's shared limiter behind a local one. Turn a disabled credential back on with `weir admin providers credentials NAME update LABEL disabled=false`, and a provider with `weir admin providers update NAME disabled=false`.

### Probing and recovery

One instance at a time tests what is out of service and brings it back:

- a credential weir turned off because the provider refused it is tested with its models list, which costs nothing, or, where an endpoint has none (Vertex AI, Bedrock) or it fails for another reason, with a 16-token request for a model a route sends it. When the test succeeds, weir turns the credential on in the database, sends `credential.recovered` and tells every instance through `NOTIFY`. A provider without credentials that weir turned off is tested the same way and sends `provider.recovered`;
- a target cooling down for an overload, or a credential cooling down for a 402 or 403, is tested with a 16-token request; success ends the cooldown in every instance. A target of an `embedding` or `rerank` route is tested with a one-word embedding or a one-document rerank instead, a `transcription` target with half a second of silence as a WAV file, two seconds at Bailian, a `speech` target with "ok" in the voice `alloy`, and an `image` target with the models list alone. Rate limit cooldowns end when the provider said they would and are not tested.

The first test comes `probe.min_backoff` after the provider or target went out, and the wait doubles after each failure up to `probe.max_backoff`. A provider or credential an admin turned off (`disabled_by: admin`) stays off, and `no_probe: true` keeps the prober away from a provider and its credentials altogether. The instance that probes holds a lease in PostgreSQL, renewed every `probe.interval` for three intervals; when it stops it lets the lease go, and when it dies another instance takes over once the lease expires, starting its backoffs afresh. Turning a provider on and ending a cooldown are idempotent, so a success alerts once even across a change of holder.

### Proxies

Upstream requests use the environment's proxy settings, a provider's own `proxy` URL, or a proxy of the pool by `proxy_id`: a named proxy (`/weir/v1/admin/proxies`, the console's proxies page) that many providers share, so that changing its address changes them all. The admin API shows the password in a provider's own `proxy` as `***`; a `proxy` sent back like that keeps the stored password, and one with another address or user needs its password again.

One instance at a time, holding a lease in PostgreSQL like the prober, tests every pool proxy each `proxy.check_interval` with the same request as the console's test button: a fetch of Cloudflare's trace page through the proxy, at most 5 seconds, four proxies at once. Two failed tests in a row mark the proxy **down**: every provider that uses it is skipped as `proxy_down` in every instance, so requests go straight to the route's other targets instead of first waiting on the dead proxy; weir does not fall back to a direct connection. One successful test marks it **up** again and its providers take requests at once. Each change is written to the `proxies` row, under a row lock, spread by `NOTIFY` like a disabled provider, and sends `proxy.down` or `proxy.recovered` once. A test from the console counts like a background one. Changing a proxy's address or credentials forgets its tests, which brings its providers back until the next test. The prober leaves alone the providers whose proxy is down.

Proxy JSON shows the last test as `check` (`at`, `ok`, `latency_ms`, `ip`, `country`, `error`), `state` (`up`, `down`, or `unknown` before the first test), `down_since` and `failures`, the tests failed in a row; a provider whose pool proxy is down shows `proxy_down: true`. Only pool proxies are tested: a provider's own `proxy` URL is not, and a dead one is still noticed only when its requests fail.

## Quotas

Many upstreams sold as plans or prepaid accounts say what a key has left: a balance, or allowance windows that renew, such as a coding plan's five hours and week. A provider's `quota` says how weir reads them; weir reads each credential with its own secret, so an allowance per key is per credential and an account's balance shows on each of its keys.

| `kind` | Reads | Endpoint, by default from the provider's `openai` endpoint |
| --- | --- | --- |
| `deepseek` | the balance and whether it suffices ([Get User Balance](https://api-docs.deepseek.com/api/get-user-balance)) | `GET https://api.deepseek.com/user/balance` |
| `moonshot` | the available balance, in yuan on `api.moonshot.cn` and dollars on `api.moonshot.ai` ([Check Balance](https://platform.moonshot.cn/docs/api/balance)) | `GET …/v1/users/me/balance` |
| `openrouter` | the key's credit limit as a window (`total`, or `daily`, `weekly`, `monthly` renewing at the next UTC day, Monday or month) and each of its `budgets` with their `resets_at` ([Get current API key](https://openrouter.ai/docs/api-reference/api-keys/get-current-key)) | `GET …/api/v1/key` |
| `siliconflow` | `totalBalance` ([Get user info](https://docs.siliconflow.com/en/api-reference/userinfo/get-user-info)) | `GET …/v1/user/info` |
| `minimax` | the Token Plan's five-hour and weekly windows, in percent ([usage rules, API query](https://platform.minimax.io/docs/m-plan/usage-rules)); needs the plan's key | `GET https://api.minimax.cn/backend/account/token_plan/remains_percent`, `api.minimax.io` for a provider on `minimax.io` |
| `grok` | a Grok subscription's share of credits used in its period (`week`, `month`), when it renews, its tier as `plan`, and a prepaid balance; the Grok CLI's own reading, which xAI does not document | `GET https://cli-chat-proxy.grok.com/v1/billing?format=credits` |
| `zhipu` | a GLM Coding Plan's `5h` and `week` prompt allowances and its monthly tool calls (`tools month`), its level as `plan`; the endpoint Zhipu's own coding tools read ([ZCode](https://github.com/zai-org/ZCode)), with the key sent bare | `GET https://open.bigmodel.cn/api/monitor/usage/quota/limit`, `api.z.ai` for a provider on it |
| `kimi` | a Kimi Code plan's `5h`, `week` and `month` windows, as the official [Kimi CLI](https://github.com/MoonshotAI/kimi-cli) reads them | `GET https://api.kimi.com/coding/v1/usages` |
| `sub2api` | a [sub2api](https://github.com/Wei-Shaw/sub2api) relay key's quota, 5-hour, daily and weekly limits, a subscription's daily, weekly and monthly limits, or a wallet balance | `GET …/v1/usage` |
| `newapi` | a [new-api](https://github.com/QuantumNous/new-api) or one-api relay key's limit less what it used, as its balance in dollars; a key without a limit has none | `GET …/v1/dashboard/billing/subscription` and `…/usage` |
| `json` | any JSON endpoint, through paths | `url`, required |
| `off` | nothing, turning off the preset's reader | |

The `deepseek`, `moonshot`, `siliconflow`, `openrouter` and `grok-oauth` presets read their quota without being asked; set `quota` to `{"kind":"off"}` to stop it. Other readers are set on the provider, such as `quota='{"kind":"zhipu"}'` on a provider of a GLM Coding Plan key. A plan sold for one person's use in the vendor's own coding tools may not allow a shared gateway; check its terms before routing a team through it.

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

### Subscriptions

What weir can tell of a subscription depends on what the vendor lets a program read:

| Subscription | What weir shows | How |
| --- | --- | --- |
| ChatGPT plan through [Codex with ChatGPT sign-in](#codex-with-chatgpt-sign-in) | the plan's five-hour and weekly windows used and when they renew, and credits left, for each member's ChatGPT account | the `x-codex-*` headers ChatGPT's Codex backend puts on every answer, which weir also passes on to the Codex client for its status |
| [Linked ChatGPT plan](#linking-a-chatgpt-plan-in-the-browser) | the same windows, if the answers carry those headers | OpenAI offers this sign-in no usage API and asks apps to link to [ChatGPT's usage page](https://chatgpt.com/settings/usage) instead |
| [Grok subscription](#linking-a-grok-subscription-by-device-sign-in) | the share of credits used in the period, its renewal and tier | the `grok` reader, by default |
| GLM Coding Plan, Kimi Code, MiniMax Token Plan | their windows | the `zhipu`, `kimi` and `minimax` readers |
| [Claude organization linked for billing](#linking-a-claude-organization-in-the-browser) | nothing read: Claude Platform shows an app neither the organization's spend nor its cap | set a [balance by hand](#balances-set-by-hand) if the organization prepays |
| Claude Pro, Max or Team subscriptions | not supported | Anthropic permits their sign-in only in Claude Code and Anthropic's own apps and does not allow a gateway to route requests through those credentials; use API keys or a linked organization |

Windows that answers carry are read with every answer; weir keeps those of a stored credential in the database, once a minute, so that every instance sees them and a spent window rests the credential until it renews, and those of a Codex client's own account in each instance's memory, for the quota view, the gauges and alerts, named by member and the start of the account ID. Either alerts like a read, at most once a minute an account. `weir admin providers quota codex` lists the accounts this instance has seen.

### Balances set by hand

Some vendors tell no program what an account has left: OpenAI and Anthropic API keys, Gemini, Mistral, Groq and the cloud platforms among them. For those, an admin sets a credential's `balance` to what the vendor's console shows now, and weir counts down from it: every quota round it subtracts the cost of the credential's requests since then, summed from `usage_logs` at the credential's `price_rate`, converting dollars to yuan at `pricing.cny_per_usd` for a balance in `CNY`.

```sh
weir admin providers credentials openai update default balance='{"amount":"120","currency":"USD","low":"20"}'
weir admin providers credentials openai update default balance=null   # stop counting
```

`balance` is `{"amount", "currency", "low"}`: the amount, a decimal string not below zero; `USD` (the default) or `CNY`; and the estimate under which `provider.balance_low` alerts, at most once a day. weir stamps `since` when the amount or currency changes, so after a top-up set the new balance again; changing only `low` keeps counting. After a top-up to the same amount, send a `since` later than the one shown: weir then counts from the moment of the change. The credential then shows in `weir admin providers quota` and on the dashboard with its estimate, `estimated: true` and source `manual`, beside the vendor's own reader if the provider has one; a reader's balance takes precedence over the estimate. An estimate is only as good as weir's prices, and requests that did not go through weir are not counted, so an estimate at or under zero alerts but never rests the credential; use a `spend_cap` to stop spending.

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

An application may record the ward app it serves: `weir admin apps update editor ward_issuer=https://ward.example ward_app_id=editor`, and clearing both fields unlinks it. weir checks the link with ward before it saves it, with the app's read-only key from `ward.secret_keys`: ward must say that the key is this app's and only reads. Otherwise the application stays as it is. weir asks ward's HTTP side beside `ward.jwks_url`, when that ends with `/.well-known/jwks.json`, else at `ward.issuer`. Without `ward.address` weir refuses links. A link grants no model access and does not turn a ward token into an inference key; keys, grants and usage stay weir's, so unlinking changes no key ID or budget.

An administrator can look up the linked application with `GET /weir/v1/admin/apps?ward_issuer=…&ward_app_id=…`. URL-encode both values. The response contains an `apps` array with one application or an empty array. The Ward app ID is case-sensitive, and the issuer may have a trailing slash. Conflicting stored links that differ only by a trailing slash return HTTP 409. This lookup takes no pagination parameters. Omit both Ward parameters to use the paginated application list.

### Charging your users

The model keys stay on your backend, which calls weir for its users. If they sign in at weir too, leave their ward app out of `ward.self_service_apps`: keys that they made for themselves would use models that nobody charges them for.

An application that charges its users for what their requests cost needs every request accounted for. Usage is normally written about a second after a request, so a weir that is killed loses the last ones. Turn on `durable_usage` for the application to store it first:

```sh
weir admin apps update editor durable_usage=true
```

From the next request on, without a restart:

- weir stores that a request is under way before it calls a provider. When it cannot, it answers 503 and calls none.
- The end of an answer, which is the whole body or, of a stream, the events that end it or one of its choices, waits until the usage is committed. The text of a stream comes as before. Whoever got a whole answer has its usage stored; audio counts as whole when the response ends.
- When the usage cannot be stored within five seconds, a body becomes a 503 and a stream breaks off before its end, both logged as `usage_unavailable`, and weir keeps trying to store it.
- When weir is killed during a request, any instance logs it as `interrupted`, with an `unknown` cost, within about 75 seconds.
- When the client leaves early, weir reads the answer to its end, for at most `usage.linger_timeout`, to charge what the provider reports, reasoning that nobody saw included. Only then does it estimate. The request keeps its concurrency slots meanwhile, so leaving frees none sooner than staying.
- Only so many answers are read on at once on an instance: `usage.linger_limit_per_user` of one end user, `usage.linger_limit` of the application, and no more than half of a credential's `max_concurrency`, rounded down, because other applications may wait for its slots. One beyond that is estimated at once, which weir logs, once a minute for each application and limit, and counts in `weir_linger_refused_total`. Requests that name no end user share the places of their key: when several users share one, turn on its `end_users` and name them; users with a key each need no name. Several instances sharing a credential each give it half, so let a charging application that shares one with others have a credential of its own, or leave its limit wide.
- When the client left and weir has to estimate, the estimate includes a guess at reasoning that was not shown, by the time the model was **seen** to reason: while the provider's stream says so, or, as Chat Completions and Gemini do not say, from its first event to its first word when the model is known to reason or was asked to. That time counts at the speed weir measured the target to write at, or `usage.unseen_tokens_per_second` before it has, up to `usage.unseen_token_limit` tokens and the request's output limit; reasoning that was shown is part of it, not added to it. It would rather miss some than charge for what never happened, so nothing is guessed for a request that says not to reason, for the time before the provider's first event, which may be its queue, for pauses between words, or for an answer that was not streamed.
- What that leaves open: a provider that sends nothing until it has reasoned, as Chat Completions may, looks like one that queues. A client that leaves such an answer when its places to be read on are taken pays for the input and the words it got, not for the reasoning. **Limit how many requests one user may have under way** in your application to `usage.linger_limit_per_user`, or raise that to match, so that nobody fills the places with answers of their own.
- A model without a full price is refused with a 403 (`unpriced`), as nobody could be charged for it: chat takes a price for input and output, and for web searches when the request asks for them. Transcripts in plain text and bare audio have no room for a count of tokens and take a price by the second or the character, and image edits take one for input images too, unless images are priced each. weir logs the model and the provider, `weir admin models unpriced` and the console's models page list them with what is refused (`refused`: `all`, `web_search`, `plain_text`, `plain_audio` or `image_edit`), and `pricing.fallback` counts as a price, with estimated costs. Tokens from a cache without a price of their own are charged as other input, as an estimate.

It costs each request two short transactions, on connections of their own: while the database is slow to store usage, the application's requests are refused with a 503 within about two seconds, and other applications go on as before. Bodies are held in memory until their usage is stored.

### Charging with the Go SDK

A Go backend needs to write none of that. [`github.com/luminyra/weir/sdk/go`](sdk/go), package `weir`, gives each call a trace of its own and reads what it cost, and [`weir/sdk/go/meter`](sdk/go/meter), a module of its own, makes it the meter of till's [`usage`](https://github.com/luminyra/till/tree/main/sdk/go#charging-for-usage), which holds a customer's credit and takes what was used. Models are called with the vendors' own SDKs:

```go
costs, err := weir.New(weir.ClientConfig{URL: "https://models.example.com", Tokens: machine}) // ward.NewMachineTokens
cfg := usage.Config{}
m, err := meter.New(costs, meter.Config{Price: meter.RoundUp(toll.Cent)}, cfg)
charges, err := usage.New(till.Credits, m, usage.NewPostgres(db), cfg)
go charges.Run(ctx)

models := openai.NewClient(option.WithBaseURL("https://models.example.com/v1"), option.WithAPIKey(weirKey),
	option.WithHTTPClient(&http.Client{Transport: &weir.Transport{}}))

trace := weir.NewTrace()
c, err := charges.Hold(ctx, usage.Request{ID: requestID, Customer: userID, Currency: "USD", Max: 50, Ref: trace.ID()})
answer, err := models.Chat.Completions.New(weir.WithTrace(ctx, trace), params)
c.Ref = trace.ID()
charges.Done(ctx, c)
```

It needs `durable_usage`, and a machine at ward with the role `weir.usage.read` (see [Usage of an application](#usage-of-an-application)). See the [SDK](sdk/go/README.md) for its errors and for charging without till, and [quay's chain example](https://github.com/luminyra/quay/tree/main/examples/chain) for a whole app.

### Usage of an application

A backend reads what its own application used with a ward access token that has one of `ward.usage_roles`, and needs no admin right:

```sh
curl "$weir/weir/v1/app/costs/$trace_id" -H "Authorization: Bearer $token"
curl "$weir/weir/v1/app/usage?by=day&split=model" -H "Authorization: Bearer $token"
```

`/app/costs/{trace_id}` answers with the trace's requests, those under way included with `durable_usage`, their `cost`, its `status` (see [Cost status](#cost-status)) and whether it is `settled`: charge your user once it is, by the request's `id`, which never repeats. The totals are of all `request_count` requests; `requests` lists the first 100. `withheld_cost` is the part of `cost` of requests that ended as `usage_unavailable`, listed or not: their users got no whole answer, so you may not want to charge it. `cost_may_be_low` marks an estimate with a part nobody saw (see [Cost status](#cost-status)); charge it like any other. A trace without requests is a 404 with the reason `WEIR_TRACE_NOT_FOUND` in its `details`: any other 404 is not weir's word on the trace, such as that of a gateway without a route, and must not pass for "free". `/app/usage` shows a model under the name the application asked for.

Your backend must make a `traceparent` of its own for each request to charge for, and not pass one on from its users, who could otherwise mix up their bills. Every answer names the trace that weir recorded in `X-Weir-Trace-Id`. A trace may stay `pending` for as long as weir reads on after the client left. One that is `unknown` can still change for a few minutes, when an instance that was cut off comes back to say what a request cost: wait that long before you release what you held for it.

The role reads these two endpoints alone, for the one weir application linked to the ward app of the token (`ward_issuer` and `ward_app_id`), which must be one of `ward.apps`. It gets no prompt or answer, which weir does not keep, nor the provider, its credential or the client's address, and makes no member. With `ward.admin_roles` as well it is an admin, who names the application with `?application=`. Give it to a machine of the app in ward:

```sh
curl "$ward/v1/machines" -H "Authorization: Bearer sk_..." -d '{"kind":"billing","displayName":"Billing","roles":["weir.usage.read"]}'
```

### Provider grants

Use `allowed_providers` to restrict all inference keys in an application to specific providers, each with its pool of credentials. The application's model grants and the key's model policy still apply.

In the console, edit an application and select its providers. In the CLI, use the provider IDs shown by `weir admin providers list -o json`:

```sh
weir admin apps update editor 'allowed_providers=["<primary-provider-id>","<backup-provider-id>"]'
```

`["*"]` allows all current and future providers and is the default. `[]` blocks all inference providers. Omit the field in a PATCH to leave the current grant in place. Grants follow provider IDs through renames. A provider recreated with the same name needs a new grant.

Model discovery hides routes with no granted provider. Inference, direct provider calls, native token counting, and retry candidates all use the same grants, including for nested routes and admin keys making model calls. A request keeps the grants it had at admission for its attempts. Restrict the application to one provider to keep failover within its credential pool. A provider that points at a relay grants the models served through that relay, with finer restrictions controlled by the relay itself.

## Members and ward

weir runs in one of two ways.

**Standalone**, without `ward.issuer`, weir keeps its own members. `weir admin bootstrap` makes the first admin and an admin key; admins add members with `weir admin members create` and issue keys to them. Admin keys call the admin API.

**With ward**, ward is the identity source. The admin API and the CLI take ward access tokens of `ward.apps`, besides keys: a bearer token that is a JWT is checked against ward's public keys, without calling ward. The first call of a ward user makes their member, keyed by ward app and user ID; each later call brings the member's email and role up to date with the token. A user with one of `ward.admin_roles` is an admin; with `ward.member_roles` set, a user with none of them is refused. An admin whom a call finds without the role is no admin any more, refused or not, and neither are their admin keys.

```sh
export WEIR_TOKEN=eyJ...                       # a ward access token of one of ward.apps
bin/weir me                                    # your member, made on this first call
bin/weir me keys create name=laptop            # an inference key for yourself, shown once; for admins and ward.self_service_apps
bin/weir me keys revoke <id>
```

**Who makes keys for themselves.** Admins do, and the members from the ward apps in `ward.self_service_apps`, which is empty by default; others get a 403, and an admin makes their keys. weir pays the providers for what such a key uses, and nobody is charged for it. Name an app there only when all of its users may spend that, such as your own staff, and never the app that your customers sign up to; give the application `default` only the models meant for them, and a [budget](#budgets). Keys that members made before keep working until they are revoked.

Those members can issue keys only for `default`. Their RPM may inherit the default or be lower, and so may their TPM; when `gateway.default_tpm` is unlimited they may set any. When the default is unlimited, self-service keys must inherit it. Administrators can choose other applications and rates. Each key ID has its own RPM and TPM counters in PostgreSQL, shared by all instances.

Model calls keep using weir keys, which only the members of ward users get in this mode: a member revokes their own keys under `/weir/v1/me/keys`, and makes them there as above, and an admin may issue them as before. Members are not made by hand, nor bootstrapped. A project with `ward_organization_id` stands for that ward organization: a key a member makes while their token acts for the organization goes to the project, and a member who is not an admin may name no other project.

ward tells weir of its users by webhook (`ward.webhook`) or over NATS JetStream (`ward.events`), or both: an event that arrives twice changes nothing the second time. Over NATS an event is retried until weir has applied it, and weir serves on while NATS is away or refuses it, subscribing again by itself. When ward disables or deletes a user, or a machine that became a member, weir disables the member and revokes every key of theirs in one transaction, with an audit entry, and every instance stops accepting them at once. An admin turns the member back on with `weir admin members update NAME disabled=false`; the revoked keys stay revoked. No event and no sign-in turns a member on: an event that comes late changes at most the email of a member who is on. weir remembers in `ward_deletions` whom ward deleted, with a member or without, so that an access token from before the deletion, while it lasts, makes no member and no key. No key is made for a member who is turned off, not by an admin either, nor moved to them.

A machine that a user owns ends with them: when ward disables or deletes the owner, weir also turns off the machines of theirs that are members. Once the owner is enabled again, an admin turns each machine on.

**Roles that ward changes** come with no event. weir takes them from each token, and every `ward.check_interval`, 5 minutes by default, asks ward about the admins and the machines among its members, whose keys go on without a token. An admin without any of `ward.admin_roles` is a member from then on, and so are their admin keys, until they sign in with the role again. Those whom ward has disabled, and machines whose owner it has, are turned off as by the event, also when an admin turned them on in weir alone. Who is not at ward at all is no admin any more, and weir logs a warning; `weir user delete` settles those. Nothing changes while ward does not answer, nor for the members of an app whose key in `ward.secret_keys` ward does not confirm as that app's: weir asks for that first, at ward's HTTP side, and logs an error. The check needs `ward.address` and the key of each of `ward.apps` in `ward.secret_keys`; weir warns at the start about an app without one, whose former admins keep their admin keys until they sign in again or an admin turns them off. The model keys of somebody who lost a role keep working: revoke them, or turn the member off. When you take the role from an admin, also look in the audit log for keys that they made for others.

**When ward deletes an app**, with `app.deleted`, weir asks ward whether the app is gone, and then turns off the callers linked to it, whose keys stop working at every instance, and the members of all of its users, whose keys it revokes, each with an audit entry. No access token of the app from before makes a member or a key any more. What was used and what it cost stays. The caller `default` is never turned off. The event comes over NATS, through a consumer of its own, `<ward.events.group>-apps`, and to a webhook of ward's own configuration, whose secret goes in `ward.webhook.secrets`; the app's own webhook at ward cannot hear of it.

**A deletion that was none**, as after `weir user delete -yes` against a ward that ran on an old backup, an admin takes back with `weir admin members readmit NAME confirm=true`, or *Let in again* in the member's menu in the console, which shows such members as deleted in ward. weir then forgets the deletion and turns the member on: the user can sign in and make keys again. The revoked keys stay revoked. An access token of theirs from before the deletion is not ended: it works again until it expires, which is as long as ward gives its tokens, `tokens.access_ttl` there, 15 minutes by default. `disabled=false` alone does not do this: the member is on, and an admin may make keys for them, but the user still cannot sign in. weir asks ward first, with `ward.address` and the app's key in `ward.secret_keys`, and changes nothing when ward does not have the user or machine, has disabled them or does not answer; the refusal says which. Enable them in ward first. When ward disables or deletes them at the same moment, they end turned off, with no key that works. The audit log has it as `readmit`.

So, **after ward was restored from an old backup** and `-yes` turned off members whom ward did not have at the time:

1. Bring ward to the data that has these users. Those who only signed up again have another ID and a member of their own; there is nothing to take back.
2. List the members whom weir takes for deleted: `weir admin members list -all -o json` shows `"ward_deleted": true`.
3. `readmit` each. Those whom ward really deleted, and those whom it has disabled, are refused.
4. They, or an admin, make new keys.

**Deletions that weir missed**, as when ward could not reach its webhook for three days or weir is newer than the deletion, `weir user delete APP -config weir.toml` finds. It asks ward about every member of the app who is not turned off or still has a key that works, with the app's read-only key in `ward.secret_keys`, which goes with `ward.address`, and lists those whom ward deleted; with `-yes` it does what the event would have done, also while weir serves. IDs after the app limit it to those. It asks ward's HTTP side beside `ward.jwks_url`, when that ends with `/.well-known/jwks.json`, else at `ward.issuer`. bell, till, coffer and mast share [the rules](https://github.com/luminyra/ward/tree/main/sdk/go#users-deleted-unheard): whoever ward gives no clear answer about is left alone, and **do not use `-yes` after ward was restored from a backup** before you compared the lines. It ends with 0 when all was listed or turned off, 1 when somebody was left unsettled, and 2 for a mistake in the arguments or the configuration.

**Deck** uses OpenID Connect with PKCE and the Ward app configured for weir in Deck. The app needs Deck's address as a redirect URI and a post-logout redirect URI, and its origin among the allowed origins.

```sh
curl "${admin[@]}" "$ward/v1/apps/${app}:setRedirectURIs" \
  -d '{"redirectUris":["https://console.example.com/"],"postLogoutRedirectUris":["https://console.example.com/"]}'
curl "${admin[@]}" "$ward/v1/apps/${app}:setAllowedOrigins" -d '{"allowedOrigins":["https://console.example.com"]}'
```

A member who belongs to ward organizations picks the one that a new key is for. The role of a ward user is changed in ward; weir refuses to change it. Keys keep working beside ward.

Members and keys that existed before ward was configured keep working, and admins manage them as before.

### An app shared by several services

When the operators of several services sign in through one ward app, name it in `ward.apps`, and in `ward.admin_only_apps` as well: otherwise everybody who can sign in to that app, such as an operator of another service, becomes a weir member.

```toml
[ward]
issuer = "https://auth.example.com"
apps = ["people", "operators"]
console_app = "people"              # the member app advertised by /weir/v1/auth/methods
admin_only_apps = ["operators"]     # only weir.admin gets in from here
```

From such an app weir lets in only users with one of `ward.admin_roles`. Anybody else gets a 403 at the admin API and in the CLI, also with a role of `ward.member_roles` or `ward.usage_roles`, and no member is made. The other apps are as before. A backend that reads [the usage of its application](#usage-of-an-application) needs an app of its own.

A member whom the app made earlier is refused in the same way, and one who was an admin loses that right, for their admin keys too, when they next call with a token without the role, or at the next check of [roles](#members-and-ward). The model keys they have keep working: revoke those, or disable the member, with `weir admin members update NAME disabled=true`.

## Rate limits

A key may make `rpm` requests and use `tpm` tokens a minute, or else `gateway.default_rpm` and `gateway.default_tpm`; zero is no limit. Tokens are the uncached input, cache writes and output of each request; cache reads do not count, as in Anthropic's own input limits, so that an agent rereading a long cached context is not held back by it.

Both are counted per key in PostgreSQL, shared by every instance. Requests are counted as they start. Tokens are counted when a request ends, into a sliding minute weighed from two fixed ones, and a request is admitted while the key's count is under its limit: requests in flight are not counted yet, so a key may go over by what they use. A key over either limit gets a 429 in the client's API with `Retry-After`, recorded as `key_rate_limit` or `key_token_limit`. When the counters cannot be read, requests are admitted and the error is logged. Embeddings and rerank count their input tokens, speech its text and audio tokens; token counting counts toward `rpm` only.

```sh
weir admin keys update KEY tpm=200000
```

## Caller concurrency

Set `max_concurrency` on an application, member or inference key. A request must have capacity at every configured scope. Application limits cover every key of the application, and member limits cover all of a member's keys across applications. Zero removes that scope's cap. With several scopes full, the gateway reports application, then member, then key. All replicas using the PostgreSQL schema share the limits.

```sh
weir admin apps update editor max_concurrency=12
weir admin members update alice max_concurrency=4
weir admin keys update KEY_ID max_concurrency=2
```

The slot is acquired before a budget hold or upstream attempt and kept through fallback and streaming. Model inference, embeddings, rerank, speech and images use these limits. Token counting uses the existing request-rate limit. Rejections return `429` with `Retry-After`. The request log and console show `application_concurrency`, `member_concurrency` or `key_concurrency`; upstream capacity rejections are recorded as `credential_concurrency`.

### End users

An application that calls weir for its own users names the one each request is for, and reads back what each of them used. It does so with a key of its own, which an admin makes with `end_users=true`:

```sh
weir admin keys create member=alice application=editor name=backend end_users=true

curl http://localhost:8080/v1/chat/completions -H "Authorization: Bearer $WEIR_KEY" \
  -H 'Content-Type: application/json' -H 'X-Weir-End-User: 7f3c9e' \
  -d '{"model":"fast","messages":[{"role":"user","content":"Hello"}]}'

curl -H "Authorization: Bearer $WEIR_KEY" 'http://localhost:8080/weir/v1/me/end-users/usage?from=2026-12-01'
curl -H "Authorization: Bearer $WEIR_KEY" 'http://localhost:8080/weir/v1/me/end-users/usage?by=day&split=model&end_user=7f3c9e'
```

weir takes the end user from the first of these that names one:

1. the header `X-Weir-End-User`, on every API. weir keeps it to itself: no provider gets it.
2. `safety_identifier`, then `user`, in the body or form of OpenAI's APIs (chat, responses, embeddings, decisions, speech, transcriptions, images) and of rerank.
3. `metadata.user_id` of Anthropic's Messages. Gemini has no such field.

The fields go to the provider exactly as they did before; use the header to keep the ID from it. An ID is 1 to 128 visible ASCII characters without spaces. A header that is not one is refused with 400, while such a field, which was never meant for weir alone, names nobody and the request is served.

**Only an application's own key names end users.** On any other key the header and the fields are ignored, not refused: a member's requests are the member's, and clients such as Claude Code fill `metadata.user_id` by themselves. Members cannot make such a key for themselves. It still belongs to a member and is limited like any other, but it can read what every end user of the application used, so keep it on the application's servers.

**Reading.** `GET /weir/v1/me/end-users/usage` covers every key of the caller's application, never another application, and only requests that name an end user; other keys get 403. `by` is `end_user` (the default), `day` or `model`, `split` is `day` or `model`, `end_user` keeps one, and `from` and `to` are as in `/admin/usage`. By end user, rows are ordered by ID and come in pages, `?limit=` (default 50, at most 500) and `?after=` with the `next` of the page before; `total_cost` and `total_requests` are of the page. Records are written asynchronously, so a request shows about a second after it ends. An admin asks `/admin/usage?application=editor&by=end_user`, or `end_user=` with any other `by`; the application is required, as the IDs mean something only within it. Token counting and MCP tool calls are not in the usage log.

**Privacy.** The ID is the application's own opaque string, which weir neither reads nor resolves. Do not put e-mail addresses, names or phone numbers there: use a random ID or a keyed hash of yours. It is stored in the usage log alone, for as long as `usage.retention` keeps that, and is in no log line, span or metric label.

**Resources.** A backend may send `X-Weir-Resource` alongside the end user to name a stable resource, such as a workspace, across client sessions. Supply both IDs on the server after checking access. Resource IDs follow the end-user ID format and privacy rules. Weir keeps the header private. On an application key, an invalid resource or one without an end user gets 400.

Pass both `end_user` and `resource` to `GET /weir/v1/me/end-users/usage` for the usage of that pair. The response echoes `resource` even with zero rows. Require that echo before using the result because earlier servers ignore the filter. Older requests without the header are excluded.

An admin may set a [budget](#budgets) template with `weir admin budgets set resources:editor day=2`. Each distinct end-user and resource pair in that application gets its own windows across all keys and sessions. Only requests naming both IDs use the template. Shared budgets still apply to every request. The response above includes `daily_limit` in US dollars when a daily resource limit is enforced. Resource counters use a digest of the three IDs and expire with the budget windows and hold retention. They have no permanent hourly series or team alerts. The usage log follows `usage.retention`.

## Budgets

A team budget belongs to an application (`application:<name or id>`), a key (`key:<id>`), a member (`member:<name or id>`) or a project (`project:<name or id>`) and has limits in US dollars over `day`, `week`, `month` or a rolling duration such as `5h`. A request is charged once per applicable subject, including the application across key rotations.

Before a request goes upstream, weir reserves its most expensive outcome: its estimated input tokens at the input price (the body at four bytes a token, with each image or other base64 blob counted as 1,600 tokens instead of its size), plus its output limit at the output price, times the answers asked for (`n`, Gemini's `candidateCount`), at the price of the [service tier](#usage-and-prices) it names. It reads the request as it goes upstream, after translation and rewrite rules. A request without an output limit reserves the model's own, or `gateway.default_max_tokens` where that is unknown. Where a budget limits the request and the model can write more than `gateway.max_output_tokens`, weir sends that as the request's limit and reserves it, so a long answer ends there, as one that reached its limit; a client that wants more sets a limit of its own. A [rewrite rule](#rewrite-rules) that sets or removes the member, such as `remove: ["max_tokens"]` for a provider that refuses it, turns this off, one that caps it caps this limit too, and it does not apply to a caller's own subscription, whose API takes no limit: both reserve all the model can write.

At the presets `volcengine`, `bailian` and `siliconflow`, `max_tokens` limits the answer of most models but not their reasoning, which is billed too. There weir sends its limit as `max_completion_tokens`, which covers both, to the models documented to take it (on Ark, those whose names end in a version from 250528 on, and at most 65536), and sends none to the others, unless models.dev says that they do not reason. A request to such a model that has no limit of both, such as one with a client's `max_tokens`, reserves all the model can write, whatever it says of thinking: let clients of Ark and Bailian set `max_completion_tokens` instead, or lower the model's `max_output_tokens` in weir when you know that it writes less.

The gateway assigns a unique reservation ID independently of the client correlation ID. It settles the cost, an estimated one included, and releases confirmed failures. A lost response whose cost is unknown leaves a pending reservation until the configured hold expires. The gateway avoids replaying a transport failure when dispatch may already have occurred. A failover to a dearer target reserves the difference first, and skips the target when that does not fit. A request that does not fit gets a 429 in the client's API with `Retry-After` when the window will free enough room; a request that could never fit gets none.

## Usage and prices

Every request is logged in `usage_logs`, partitioned by month: application, member, key, project, route, the client's session (`X-Session-Id`, `Session_id` or `X-Claude-Code-Session-Id`, at most 128 characters), the application's [end user](#end-users) and resource, provider, the label of the credential that served it, upstream model, dialects, status, error kind, attempts, input, cache and output tokens, audio tokens, seconds of audio and characters spoken, image tokens and images, web searches, cost and its status, time to first byte, duration and the W3C trace ID. The writer is asynchronous and batched; a full buffer drops records rather than slow requests, a record the database refuses is dropped alone, and shutdown writes what is left.

A model's price comes from the database (`weir admin models set NAME -data '{"price":{...}}'`), then `pricing.catalog_file`, then the built-in models of the provider's own preset, then the synced LiteLLM catalog, then the built-in models of other presets, then `pricing.litellm_file`, trying `model` and then `preset/model`. In the database the name `preset/model` prices, and limits, the model at providers of that preset alone, over the settings of `model`. The built-in prices are checked against each vendor's pricing page, so they win over the synced list for that vendor's models; the synced list fills in the rest. Prices are toll prices: rates in dollars per million tokens by meter, with tiers and service tiers. A request with `service_tier`, or Anthropic's `speed`, is charged the price's `service_tiers` entry of that name, by what the provider says it served; OpenAI's `fast` is the entry `priority` where there is none of its own. An answer from a tier the price does not list is charged the standard price and logged `unpriced`, except `flex`, `batch` and `scale`, which cost no more. `pricing.fallback` prices the models no source prices. A model with neither is refused, with a 403 in the client's API, to keys whose application, key, member or project has budget limits; keys without limits are served and the request is logged with `unpriced` set. `weir admin models unpriced` lists the routed models without a full price, and weir logs a warning for each at startup and on every reload.

### Unpriced features

Some features cost more than the tokens of the model, or have another model answer. weir reads the request as it goes upstream, whatever provider it goes to, and refuses one that asks for a feature it has no price for, with a 400 in the client's API that names it and the error kind `unpriced_feature` in the usage log. The other targets of the route are tried before that.

| Refused | Unless |
| --- | --- |
| hosted tools billed apart from tokens or not known to weir: `image_generation`, `code_interpreter`, `file_search` and `shell` in a container (Responses), `code_execution` and `advisor` (Anthropic), Google Maps and `fileSearch` (Gemini) | `gateway.hosted_tools` lists the tool's type without its date. Its calls are logged `unpriced`, so keys under a budget limit and [charging applications](#charging-your-users) are still refused |
| members that choose other models, providers or plugins: `models`, `fallbacks`, `route`, `preset`, `plugins`, `provider` and the like | a rewrite rule sets the member |
| a `service_tier` or `speed` that costs more and that the model's price does not list | the price gets a `service_tiers` entry |
| Anthropic's `inference_geo` other than `global` | a rewrite rule sets it; weir then charges the standard price |
| `background`, and xAI's `deferred` in Chat Completions, whose answer is written after the response | a rewrite rule sets it; the cost is then `unknown` and the budgets keep the reservation until it expires |

A model that a tool or member names must also be one the key may use. Functions, custom tools, web search, MCP servers and the tools a client runs itself, such as `bash`, `apply_patch` and `computer`, pass as they came, and so do Gemini's code execution and Anthropic's web fetch, which cost their tokens only. What a rewrite rule sets is the admin's choice and passes. A caller's own subscription, through the Codex login or a linked ChatGPT or Claude account, keeps all of these but `background` and `deferred`.

### Cost status

`cost_status` says how far a cost can be trusted. `/admin/usage` totals the estimated part as `estimated_cost` and counts `unknown_requests`.

| Status | When |
| --- | --- |
| `exact` | the price of the usage the provider reported, or of what it bills by; zero for a request that weir refused or a provider answered with an error |
| `estimated` | the client left or the provider broke off, the provider reported no usage, or `pricing.fallback` priced it; with `cost_may_be_low` when part of it is unseen: the model is known to reason, or was asked to, and may have done so without showing it, or a whole answer, not a stream, never came. That part is left out, so the request may have cost more, or guessed for [charging applications](#charging-your-users), and then the cost may be too low or too high. A request that says not to reason is not marked |
| `unknown` | a provider got the request and gave no usable answer, or answers in the background, weir stopped during it, or the model has no full price |
| `pending` | under way; only `/app/costs` shows it, and only with `durable_usage` |

An estimate counts the input like budgets do, and the text, reasoning and tool arguments received, those of custom tools and of further choices (`n`) included, at four bytes a token; what the provider did report wins where it is higher, and its usage for the whole answer wins altogether. Budgets are charged the estimate. It leaves out reasoning a provider does not send, except for the clients of [charging applications](#charging-your-users) that left; it knows nothing of a cached input it did not report. A client that leaves before the first byte is charged the input.

When a client leaves, weir ends the call to the provider rather than read on: most providers stop generating then, while reading on would pay for an answer nobody gets and keep a concurrency slot. An application with [`durable_usage`](#charging-your-users) has its answers read on for a while; another that wants exact costs reads its streams to the end.

### Built-in models

weir ships the common models of each provider preset and cloud platform, so that a gateway with no catalog sync, even an air-gapped one, knows their context windows and prices: Claude, GPT, Gemini, Grok, Mistral, the open-weight models on Groq, Cohere, Voyage AI and Jina AI's embedding and rerank models, DeepSeek, Kimi, GLM, Qwen, Doubao, MiniMax, and the models on SiliconFlow, OpenRouter, Vertex AI, Amazon Bedrock and Azure OpenAI. Each comes with its input, output and cache prices, with long-context tiers and service tiers where the vendor has them, the vendor's pricing page and the day it was checked. `scripts/catalog.go` (`make catalog`) writes the list, `internal/adapter/catalog/presets/models.json`, from LiteLLM's price list and models.dev; review its diff against the vendors' pages before committing it. Where the catalogs are wrong or silent, the script's `fix` entries hold the rates read off the vendor's page. Vendors that price by the hour of day get the rate billed most hours of the week: DeepSeek's off-peak price, SiliconFlow's daytime one.

Moonshot, Zhipu, Bailian, Volcengine, MiniMax and SiliconFlow bill in yuan. Their prices stay in yuan in the list and are converted to dollars at `pricing.cny_per_usd`, `6.68` unless you set it; weir records every cost in dollars. Set the rate your books use, or price those models yourself.

`weir admin presets models [PRESET]` and `GET /weir/v1/admin/presets/models` list them with the price weir charges now and where it comes from, `custom`, `catalog_file`, `synced`, `preset` or `litellm_file`, and the routes that already use them. `weir admin presets routes PROVIDER [MODEL...]` creates a route for each, named as the preset suggests (`claude-sonnet`, `gpt-sol`, `glm`, `kimi`, …) with the provider's model as its one target, and skips a name that is taken. The console's Models & prices page does both, and its route form suggests these models, with price and context window, for the provider you pick.

### Model catalog

weir keeps two public catalogs in PostgreSQL: [models.dev](https://models.dev)'s model metadata (context window, output limit, modalities, reasoning, tool use) and LiteLLM's price list, imported with `toll.ImportLiteLLM`. Every `catalog.interval` one instance fetches them, claimed through the database so the instances do not all fetch, stores what it read and tells the others to load it. A fetch that fails, answers anything but 200, exceeds `catalog.max_bytes` or does not parse keeps the last good copy and records the error. The admin's own models win over the catalog, for prices, context windows and output limits alike: `weir admin models set` replaces a model's settings, `weir admin models update` changes the ones it names.

Each sync logs the models that came, went and changed price, and with `catalog.alert` sends them as a `catalog.changed` alert. `weir admin catalog sync` syncs at once; `weir admin catalog` shows each source's last sync and error; `weir admin catalog get MODEL` shows what weir knows of a model and the price it charges. Fetches use the environment's proxy settings, retry transient failures and time out after `catalog.timeout`.

## Alerts

weir posts alerts to webhooks through a hail queue in PostgreSQL, retried with backoff for up to 72 hours. Alerts are off until `alerts.enabled = true`, and each endpoint, from the configuration or the admin API, is sent nothing until it is enabled too. A disabled endpoint in the configuration is not checked, so a half-filled one never blocks startup; one in the database is checked when saved but sent no alerts. A test is not an alert: `weir admin alerts test` and the console's Send test reach a disabled endpoint too, so an endpoint can be configured, tested and then enabled:

```toml
[alerts]
enabled = true

[[alerts.endpoints]]
enabled = true
name = "ops"
url = "https://hooks.slack.com/services/..."
format = "slack"
```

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
| `provider.balance_low` | a read found a credential's balance under its quota's `low_balance`, or an admin's estimated balance under its `low`, at most once a day |
| `credential.spend_capped` | a credential reached its `spend_cap`, once per renewal of its window |
| `credential.out_of_credit` | a vendor answered 402 for a model: the account behind the credential has no credit left, or no billing for it; names the model and the vendor's message, at most once a day |
| `proxy.down` | a pool proxy failed two background tests in a row; names the proxy, the error and the providers that stop taking requests, once per outage |
| `proxy.recovered` | a pool proxy that was down passed a test; its providers take requests again |
| `alert.test` | `weir admin alerts test NAME` |

An endpoint's `format` is `standard` (Standard Webhooks JSON, `{"type", "timestamp", "data"}`, signed with a `whsec_` secret that weir generates and shows once when none is given), `feishu` (also for Lark, Feishu's international edition), `wecom`, `dingtalk` or `slack`: a chat message that [hail/bot](https://github.com/luminyra/hail#alert-chat-bots) renders, titled `[weir]` and the alert's kind, with its severity as the color or label: a Feishu card with a red (critical), orange (warning), blue (info) or green (enabled again) header, WeCom or DingTalk markdown, or Slack blocks with a plain text fallback. Feishu and DingTalk bots with a signing secret take it as `secret`; weir signs each attempt when it is sent. Feishu, WeCom and DingTalk bots answer HTTP 200 even when they refuse a message, so weir reads their error code and retries a refused alert like a failed one. `events` filters by type, such as `["budget.*"]`. Manage endpoints with `weir admin alerts create name=ops url=https://... format=slack enabled=true`, and turn one on or off with `weir admin alerts enable ops` and `disable ops`, or the switch in the console; the API shows only the URL's host, since bot URLs carry credentials, and never the secret. Endpoints may not resolve to private addresses unless `alerts.allow_private_networks` is set.

## Admin API

Under `/weir/v1/`, JSON in and out, authenticated with a key like the model APIs or, when ward signs members in, with a ward access token. `/weir/v1/admin/...` needs an admin key, a key with `admin: true` of a member with role `admin`, or the token of an admin. Every change is written to the audit log and reaches every instance at once through PostgreSQL `LISTEN`/`NOTIFY`.

| Path | Methods |
| --- | --- |
| `/auth/methods` | GET, without a credential: how members sign in besides keys, `ward` (`issuer` and `client_id`, or null); `password` is always false |
| `/weir/v1/me`, `/me/keys`, `/me/usage`, `/me/budgets` | GET: the caller's member, keys, usage and budgets; `/me/usage` takes `by`, `from`, `to` and `session` like `/admin/usage`; with a ward token, `/me` shows the ward identity, and keys and usage span every application |
| `/me/end-users/usage` | GET `?by=end_user\|day\|model&split=&from=&to=&end_user=&resource=&limit=&after=`: what the end users of the caller's application used, for the application's own keys (see [End users](#end-users)) |
| `/me/keys` POST | with a ward token: `{"name", "application", "project", "allowed", "rpm", "tpm", "expires_at"}` makes a key for the caller, never an admin key, and returns it once; 403 for a member who is no admin and not from one of `ward.self_service_apps` |
| `/me/key-options` | GET: what a key the caller makes may have: `models`, the routes the default application grants, none for one who may make no key, and `default_rpm` and `default_tpm`, zero for none |
| `/me/keys/{id}` DELETE | revokes a key of the caller's and returns it |
| `/admin/apps`, `/admin/members`, `/admin/projects`, `/admin/keys`, `/admin/providers`, `/admin/routes` | GET, POST; `/{id}` GET, PATCH, DELETE; `{id}` is an ID or a name |
| `/app/costs/{trace_id}`, `/app/usage` | GET, with a role of `ward.usage_roles`: what the requests of a trace cost the [caller's application](#usage-of-an-application), and its usage by `by` and `split` (day, model, route, key, member, project or session), `from`, `to` and `session`; an admin adds `application` |
| `/admin/keys` POST | returns the key once, as `key`; `"disabled": true` makes it turned off, `"end_users": true` the application's own (see [End users](#end-users)); a PATCH changes both |
| `/admin/keys/{id}` PATCH | `{"revoked": true}` revokes; `{"disabled": true \| false}` turns the key off and on again, refused like a revoked key while off but keeping its settings; `{"member": ..., "application": ...}` moves the key to another member or application (ID or name; `""` is the default application), its secret unchanged, and the audit entry keeps where it was; an unknown application is 400. A caller cannot revoke, disable, demote or move their own key |
| `/admin/providers/{id}/test` POST | `{"model": "...", "dialect": "", "credential": ""}` sends a small request to each endpoint, with the named or the first enabled credential, and reports status, latency and the reply; a model of an `embedding` or `rerank` route is tested with an embedding or a rerank |
| `/admin/providers/{id}/models/upstream` | GET `?credential=`: the models the provider's upstream lists, `{"models": [{"id"}]}`, sorted, read with the named or the first enabled credential through the provider's proxy; nothing is saved. 400 for an endpoint without a list (Vertex AI, Bedrock), 502 with the upstream's status when it fails |
| `/admin/proxies` | GET, POST `{"name", "url", "username", "password", "description"}`; `/{id}` GET, PATCH, DELETE (refused while a provider uses it); `/{id}/test` POST tests it now and records the result; `/test` POST tests one not saved. A proxy shows `check`, `state`, `down_since`, `failures`, `has_password` and its `providers`, never the password |
| `/admin/routes/{id}/status` | GET: each target and credential of the route as this instance sees it: `available`, `cooling_until`, `rate_limited`, and the measured `ttft_ms`, `tokens_per_second`, `samples` and `measured_at` |
| `/admin/quota`, `/admin/providers/{id}/quota` | GET: the quota of each credential of every provider with a quota source, or of one: `source`, `windows` (`name`, `used`, `limit`, `unit`, `resets_at`, `span`), `balance`, `currency`, `available`, `read_at`, `error`, `error_at`, `exhausted` and `rests_until` |
| `/admin/providers/{id}/quota/refresh` | POST: reads the provider's quotas now and shows them |
| `/admin/providers/{id}/credentials` | GET, POST `{"label", "secret", "weight", "disabled", "max_concurrency", "min_interval_ms", "search_min_interval_ms", "price_rate", "spend_cap", "balance"}`; `/{cred}` GET, PATCH, DELETE; `{cred}` is an ID or a label; not paged. Credentials with a spend cap show the read-only `spent` and, while capped, `capped_until` |
| `/admin/models`, `/admin/models/{name}` | GET; PUT replaces `{"price", "context_window", "max_output_tokens"}`, PATCH changes the members it names, DELETE |
| `/admin/models/unpriced` | GET: route targets whose models have no full price, or none for some requests; `refused` says which requests of [charging applications](#charging-your-users) are refused |
| `/admin/safety-policies`, `/admin/safety-policies/{id}` | GET, POST `{"name", "description", "disabled", "check_request", "check_response", "word_lists", "detectors", "moderation"}`; GET, PATCH, DELETE; both directions are checked unless set; a PATCH replaces `word_lists` and `detectors` whole (see [Content safety](#content-safety)) |
| `/admin/safety-policies/{id}/test` POST | `{"text": "..."}` shows what the word lists and detectors do with a text: `blocked`, `text` and `findings`; it calls no moderation endpoint and records nothing |
| `/admin/mcp-servers`, `/admin/mcp-servers/{id}` | GET, POST `{"name", "description", "url", "enabled", "token", "headers", "timeout_ms", "max_result_bytes", "rpm", "log_arguments"}`; GET, PATCH, DELETE; `enabled` is false unless set. A server shows `has_token` and `header_names`, never their values; a PATCH replaces `headers` whole (see [MCP gateway](#mcp-gateway)) |
| `/admin/mcp-servers/{id}/tools`, `/admin/mcp-servers/{id}/refresh` | GET: the server's `tools` as this instance last read them, those `skipped` and why, `protocol_version`, `read_at` and `error`; POST to `refresh` reads them now, whether the server is enabled or not |
| `/admin/mcp-servers/{id}/grants`, `/admin/mcp-servers/{id}/grants/{app}` | GET; PUT `{"tools": ["search"]}` or `["*"]` lets an application use the tools in place of those granted before, DELETE takes them away |
| `/admin/mcp-calls` | GET `?application=&member=&server=&outcome=`: the log of tool calls, newest first |
| `/admin/alerts`, `/admin/alerts/{id}` | GET, POST `{"name", "url", "format", "secret", "events", "enabled"}`; GET, PATCH, DELETE; `enabled` is false unless set, and a disabled endpoint is sent no alerts |
| `/admin/alerts/{id}/test` POST | sends a test alert at once and reports `ok` and `error`, whether the endpoint is enabled or not |
| `/admin/budgets`, `/admin/budgets/{subject}` | GET with spending; PUT `{"limits": [...]}`, DELETE |
| `/admin/usage` | GET `?by=application\|member\|project\|key\|route\|provider\|credential\|model\|day\|session\|end_user&split=&from=&to=&application=&member=&project=&session=&end_user=`; each row totals requests, errors, input, cache and output tokens, `audio_tokens`, `audio_seconds`, `characters`, `image_tokens`, `output_images`, `web_search_calls`, cost, `estimated_cost` and `unknown_requests`, with the median time to first token (`ttft_p50_ms`) and the median and 95th percentile duration of successful requests (`duration_p50_ms`, `duration_p95_ms`); `split` takes a second dimension and divides each row by it, as `by=day&split=model` for a chart; `end_user`, as `by` or as a filter, needs `application`, and by end user the rows come in pages ordered by ID (see [End users](#end-users)) |
| `/admin/usage/recent` | GET `?application=&member=&project=&session=&end_user=&trace_id=&from=&to=`: the requests, newest first; `end_user` needs `application`, and `from` (included) and `to` (not included) are RFC 3339 or `YYYY-MM-DD` in UTC, without which the whole log is listed |
| `/admin/audit` | GET `?actor=&action=&resource=&from=&to=`: the audit log, newest first. `actor` is the member who made the change, by ID or name, `action` and `resource` are the log's own words, such as `update` and `provider`, and `from` (included) and `to` (not included) are RFC 3339 or `YYYY-MM-DD` in UTC; without them the whole log is listed |
| `/admin/capacity` | GET: live in-flight counts and limits for capped credentials across all replicas |
| `/admin/routing/recent` | GET `?route=`: up to 30 retries, skips and failures from the last 500 requests within the past hour |
| `/admin/catalog` | GET: each catalog source's last sync, model count and error |
| `/admin/catalog/sync` | POST: syncs the catalogs at once and reports what changed |
| `/admin/catalog/models/{name}` | GET: a model's synced metadata, the admin's override, and the context window, output limit and price weir uses |
| `/admin/status`, `/admin/presets` | GET |
| `/admin/presets/models` | GET `?preset=`: the built-in models, with `price` in dollars, `listed_price` in yuan for vendors billing in yuan, `source`, `checked`, the price weir charges (`charged`, `price_source`) and the `routes` using them |
| `/admin/presets/routes` | POST `{"provider": NAME, "models": [...]}`: creates the routes of a provider's built-in models, all of them when `models` is empty; 201 with `created` and `skipped` |

Lists take `?limit=` (default 50, at most 500) and `?after=`, and answer with `next`, the cursor of the following page, until the last one.

A route accepts `name`, `kind`, `description`, `strategy`, `stickiness`, `sticky`, `targets`, `rewrite`, `web_search`, `safety_policy`, `queue_limit` and `queue_wait_ms`. `safety_policy`, of a route or an application, is the ID of a [content policy](#content-safety), and `null` takes it off. The strategy can be `priority`, `weighted`, `fastest`, `quota` or `least_loaded`. Stickiness can be `auto` (the default), `session` or `off` (see [Sticky sessions](#sticky-sessions)). A target names a `provider` and `model`, or a [nested route](#nested-routes), with optional `priority` and `weight` (0 to 1000000, 0 meaning 1). The route kind is `chat` by default. Embedding, transcription and speech require an `openai` endpoint, and rerank requires a `rerank` endpoint.

A provider's `quota` is its quota source (see [Quotas](#quotas)); a PATCH replaces it whole, and `null` goes back to the preset's. A provider's `web_search` is `{"mode", "adapter", "options"}` (see [Web search](#web-search)); a PATCH replaces it whole, and `null` goes back to the preset's adapter. A route's or a provider's `rewrite` is its list of [rewrite rules](#rewrite-rules); a PATCH replaces it whole, and `[]` clears it. A provider's `models` (at most 2,000 names of at most 256 bytes, trimmed, without repeats) is replaced whole by a PATCH, and `[]` clears it.

Provider credentials are write-only: the API shows `has_credential` and each credential without its `secret`.

## Operating

- Run several instances against one database for availability; each reloads on notifications and every `reload_interval`. Cooldowns, key request rates and alert deliveries are shared through the database, and catalog syncs, probing and quota reads are claimed there by one instance at a time. `session` stickiness needs no sharing; `auto` keeps sessions per instance unless `gateway.share_sessions` is on, so behind a load balancer without client affinity turn it on.
- An hourly task creates the coming usage partitions, drops those past `usage.retention`, deletes tool calls past `mcp.log_retention`, and sweeps expired cooldowns, rate counters and alert claims.
- Keep `internal.address` private; it serves `/metrics` (see [Observability](#observability)).
- Rotate the sealing key by moving it to `secrets.previous` under its ID and setting a new `secrets.key` and `secrets.key_id`; weir seals every credential, the MCP servers' and the gateway releases' included, again at startup.
- A provider credential that does not decrypt is not used, and the others serve on: the log, the status and the credential's `problem` say so. weir keeps the stored value, also when it changes the credential's other fields or rotates the key, until you enter the secret again or restore the key. When no credential decrypts, the key is wrong, and weir refuses to load.
- Upstream requests use the environment's proxy settings, a provider's own `proxy`, or a proxy of the pool, which one instance tests every `proxy.check_interval` (see [Proxies](#proxies)).

## Observability

weir records traces, metrics and logs with [obs](https://github.com/luminyra/obs) and [sl](https://github.com/luminyra/sl), and ties them together by the W3C trace ID: one request's spans, its log records and its usage record share a `trace_id`.

### Capacity and routing dashboard

In the web console, open **Operations → Capacity & routing**. The upstream table shows shared slots in use for credentials with a configured concurrency limit. Uncapped credentials have no measured count. Select a route to see which targets are cooling down, when they recover, and the recent routing events for that route. The panel refreshes every 15 seconds after its last read completes.

A usage record keeps up to 12 routing events, including unavailable candidates, capacity rejections and retryable upstream failures. Each entry contains the provider, credential label, model, reason code and upstream HTTP status when available. Prompts, responses and credentials are excluded. A retryable outcome may still end the request when all remaining targets or the retry budget are exhausted.

### Traces

The public listener continues the trace a client sends in `traceparent`, or starts one. A chat request with one failover looks like this:

```text
POST /v1/messages                  server    http.route, http.response.status_code
└─ gateway claude                  internal  the route: resolution, budget hold, failover
   ├─ SELECT keys                  client    a database statement, through cask
   ├─ INSERT toll_budget_holds     client    a statement of the budgets, through toll
   ├─ chat claude-sonnet-4-5       client    attempt 1: weir.outcome=failover, error.type=overloaded
   │  └─ HTTP POST                 client    the request to the provider, which receives traceparent
   └─ chat claude-sonnet-4-5       client    attempt 2: weir.outcome=success, gen_ai.usage.*
      └─ HTTP POST                 client
```

| Span | Attributes |
| --- | --- |
| server, `METHOD route` | as in the OpenTelemetry HTTP conventions; the route is the API's pattern, such as `/v1/chat/completions` or `/v1beta/models/{call}` without the model, or the admin API's, such as `/weir/v1/admin/routes/{id}` |
| `gateway ROUTE` (`gateway` while the model is unknown) | `gen_ai.operation.name`, `gen_ai.request.model` and `weir.route` (the route asked for), `weir.client_api`, `weir.request_id`, `weir.member`, `weir.key_id`, `weir.session`, `weir.candidates`, `weir.attempts`, `weir.cost_usd`, `weir.error_kind`, `gen_ai.request.stream`, `gen_ai.response.time_to_first_chunk` (seconds, for a stream); events `budget reserved` (`weir.budget.estimate_usd`), `budget settled` or `budget released`, and `target skipped` |
| `OPERATION MODEL`, one per attempt | `gen_ai.operation.name` (`chat`, `generate_content`, `embeddings`, `rerank`, `transcription`, `translation`, `speech`, `image_generation`, `image_edit`), `gen_ai.provider.name` (such as `anthropic`, `gcp.vertex_ai`, `aws.bedrock`, else the preset), `gen_ai.request.model` (the upstream model), `gen_ai.request.max_tokens`, `gen_ai.request.stream`, `server.address`, `server.port`, `weir.provider`, `weir.credential` (the label), `weir.upstream_api`, `weir.attempt`, `weir.rewrite.rules`, `weir.cache.auto_breakpoints`, `weir.outcome` (`success`, `failover`, `failed` or `canceled`), `error.type` (weir's error kind, such as `rate_limit`, `overloaded` or `connection`), `weir.cooldown` and `weir.cooldown_seconds`, `weir.disabled`, and on success `gen_ai.usage.input_tokens` (cache included), `gen_ai.usage.output_tokens`, `gen_ai.usage.cache_read.input_tokens`, `gen_ai.usage.cache_write.input_tokens`, `gen_ai.usage.reasoning.output_tokens`, `weir.audio.seconds`, `weir.audio.tokens`, `weir.audio.characters`, `weir.images` and `weir.images.tokens`; a stream's attempt has a `first chunk` event and ends when the stream does |

The GenAI attributes follow the [OpenTelemetry GenAI conventions](https://github.com/open-telemetry/semantic-conventions-genai), weir's own are under `weir.`. Spans never hold prompts, responses, keys or other secrets. A failed attempt is a span error; the gateway span is one only for a 5xx, since a 4xx is the client's.

Background work runs in traces of its own, one per run: `probe`, `quota.refresh`, `catalog.sync`, `config.reload`, `maintenance`, `keys.expiry`, `proxy.check`, `budgets.sweep`, `usage.write` and `deliver <alert type>` (from otelhail, in the trace that raised the alert, with `hail.events`, `hail.attempt.duration` and `hail.event.age` metrics), with the provider, catalog and webhook requests they make as client spans. The internal listener (`/livez`, `/readyz`, `/metrics`) is not traced.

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

`/metrics` on `internal.address` serves the metrics in Prometheus form, and `telemetry.otlp_endpoint` exports them every `telemetry.metric_interval` too. obs records the standard `http_server_request_duration_seconds` and `http_server_active_requests` by `http_route`, and `http_client_request_duration_seconds` for the requests to providers, catalogs and webhooks. The scheduled background jobs are counted by `tick_runs_total`, by `tick_job` and `tick_outcome`, with `tick_run_duration_seconds`. weir's own:

| Metric | Labels | Meaning |
| --- | --- | --- |
| `weir_token_counts_total` | none | authenticated token counting requests, including rate-limited requests |
| `weir_requests_total` | `route`, `provider`, `model`, `member`, `client_dialect`, `upstream_dialect`, `status`, `error` | model requests, by the target that answered last. The route label uses the configured name, `unknown` before resolution, or `direct` for synthetic provider routes; `error` is weir's error kind, such as `budget`, `rate_limit` or `unavailable` |
| `weir_upstream_errors_total` | `provider`, `model`, `credential`, `status`, `kind` | every failed upstream attempt, failed over or not |
| `weir_request_duration_seconds` | `provider`, `model` | time to the end of a request, a histogram |
| `weir_time_to_first_byte_seconds` | `provider`, `model` | time until the first byte reached the client, a histogram |
| `weir_tokens_total` | `provider`, `model`, `member`, `type` | tokens: `input`, `cache_read`, `cache_write`, `output`, `audio_input`, `audio_output`, `image_input`, `image_output` |
| `weir_cost_usd_total` | `provider`, `model`, `member`, `project` | cost at provider prices, in dollars |
| `weir_safety_findings_total` | `policy`, `rule`, `stage`, `action` | matches of [content policies](#content-safety) |
| `weir_mcp_calls_total` | `server`, `tool`, `outcome` | calls of [MCP tools](#mcp-gateway); a tool that does not exist is `unknown` |
| `weir_mcp_call_duration_seconds` | `server`, `outcome` | time a call of an MCP tool took, a histogram |
| `weir_cooldowns_total` | `provider`, `model`, `credential`, `reason` | credentials and targets sent to cool down: `rate_limit`, `overload` (the whole target, no credential), `forbidden`, `out_of_credit` |
| `weir_targets_cooling` | `provider`, `reason` | targets and credentials cooling down now: `rate_limit`, `out_of_credit` or `other` |
| `weir_linger_refused_total` | `application`, `limit` | answers of [charging applications](#charging-your-users) estimated rather than read on, because the `user`, the `application` or the `credential` has too many |
| `weir_credential_disables_total` | `provider`, `credential` | credentials turned off because the provider refused them |
| `weir_credentials_disabled` | `provider`, `credential`, `by` | 1 for a credential off now, by `auto`, `admin` or `problem` (it cannot be used, such as one that does not decrypt), else 0 |
| `weir_provider_disables_total` | `provider` | providers without credentials turned off because the provider refused a request |
| `weir_providers_disabled` | `provider`, `by` | 1 for a provider off now, by `auto` or `admin`, else 0 |
| `weir_probes_total` | `provider`, `kind`, `result` | probes of providers, credentials and targets out of service; `kind` is `provider`, `credential` or `target` |
| `weir_target_ttft_seconds` | `provider`, `model` | this instance's moving average of a target's time to first token, which `fastest` ranks by |
| `weir_target_output_tokens_per_second` | `provider`, `model` | this instance's moving average of a target's output speed in streamed replies |
| `weir_quota_window_used_ratio` | `provider`, `credential`, `window`, `plan` | the share of an allowance window used, 0 to 1 or more, such as a plan's `5h` and `week`, as the quota reader last read it |
| `weir_quota_window_resets_in_seconds` | `provider`, `credential`, `window` | seconds until the window renews |
| `weir_quota_balance` | `provider`, `credential`, `currency`, `estimated` | the balance a reader read, or with `estimated="true"` an [admin's balance](#balances-set-by-hand) less the spending since |
| `weir_quota_balance_low` | `provider`, `credential` | 1 while the balance is under its low mark, else 0 |
| `weir_quota_exhausted` | `provider`, `credential` | 1 while the credential rests on a spent quota, else 0 |
| `weir_quota_read_failing` | `provider`, `credential`, `source` | 1 while the last quota read failed, else 0 |
| `weir_quota_read_age_seconds` | `provider`, `credential`, `source` | seconds since the last successful read |

[deploy/grafana/weir-dashboard.json](deploy/grafana/weir-dashboard.json) is a Grafana dashboard over them: traffic by route, provider, member and API, errors, latency and time to first byte percentiles, the speeds `fastest` measured, tokens, cost by provider, member, model and project, provider health, and quotas and balances: plan windows used and when they renew, balances and estimates, credentials resting on a spent quota and failing reads, with data source, provider, model and member variables. Import it in Grafana under Dashboards, New, Import. [deploy/prometheus/weir-alerts.yaml](deploy/prometheus/weir-alerts.yaml) holds alerting rules: an instance down, a high error ratio, a route with no provider, a provider or credential left off, a provider failing, long rate limits, a slow first byte, failing probes, an hourly spending threshold, a plan window at 90%, a spent quota, a balance under its low mark and a quota read failing for half an hour; add it to `rule_files` and tune the thresholds. `go test ./deploy` checks that both parse and query only metrics weir exports.

The GenAI metrics of the OpenTelemetry conventions, such as `gen_ai.client.token.usage`, are not recorded: the token, cost and latency metrics above carry the same measurements with the route, member and credential labels the dashboard uses, and recording both would double the series.

## Architecture

weir is a modular Go monolith over one PostgreSQL schema, laid out in hexagonal layers:

| Package | Holds |
| --- | --- |
| `internal/domain/...` | aggregates and their rules: `access` (members, projects, keys, ward identities), `app` (applications and grants), `upstream` (providers, their endpoints, credentials, quotas), `routing`, `spend`, `safety`, `mcp`, `alert`, `audit`, `usage` |
| `internal/application/...` | use cases, one package per capability, with the ports they need: `members`, `apps`, `providers`, `routes`, `budgets`, `safety` (which also applies the policies to text), `mcp` (with the catalog of the servers' tools), `alerting`, `reports`, `identity`, and `inference`, which admits and charges a model call and routes it: the served snapshot, candidate targets and credentials, strategies and stickiness, cooldowns and outlier ejection, context windows, and the quota view and its poller |
| `internal/port/...` | inbound adapters: `gateway` (the model APIs and their dialects, translated by its `translate` package over [loom](https://github.com/luminyra/loom), the upstream relay with failover on [lane](https://github.com/luminyra/lane)'s Forwarder, probing, and the MCP endpoint on [dock](https://github.com/luminyra/dock)), `admin` (the admin API, over the application services only) and `cli` |
| `internal/adapter/...` | outbound adapters: `persistence` (cask over PostgreSQL), `provider` (endpoints, request shapes and credentials, with `cloud` for Vertex AI tokens, AWS signatures and Bedrock event streams), `quota`, `catalog`, `pricing`, `alerts`, `moderation`, `mcpclient` (the client side of MCP) and `ward` (token verification, app checks and user events) |
| `internal/compose` | the application services built over the adapters, for the composition root and the admin API's tests |
| `internal/weir` | the composition root: an [ioc](https://github.com/luminyra/ioc) container of adapters, use cases and the process, run by [srv](https://github.com/luminyra/srv) |
| `sdk/go`, `sdk/go/meter` | the Go SDK of applications that charge their users, and the meter for till, modules of their own that weir itself does not use |

Dependencies point inward: ports and adapters depend on the application and the domain, never the reverse, and only the composition root wires concrete types together. The gateway reaches providers, prices, the catalog and quota sources only through the interfaces of `inference`, which `internal/weir` fills with the adapters. `TestLayers` in `internal/weir` fails the build when a port, the application or the domain imports an adapter, or the application or the domain a port, directly or through another package.

A model call goes through admission, routing, reservation, execution and settlement. Authorization reads the current key, member, application and budget policies together on each admission, so revocations and disabled members take effect at the next admission against the committed database state. Budget is reserved before dispatch and no database transaction is held open during an upstream call. weir tells apart a request refused before dispatch, a confirmed failure and an outcome it cannot know: it never replays a call the upstream may have accepted, and once response bytes reach the client, a failed stream ends on that upstream. Every change made through the admin API is a [writ](https://github.com/luminyra/writ) command, one per file in its `internal/application` package: it is traced (`writ.call.duration`) and logged, refused before any I/O when the caller is not allowed or the input is invalid, and run in one transaction with its audit entry, so a change whose audit entry cannot be written fails instead of committing unaudited; application and key changes also take a new workspace revision in it. PostgreSQL notifies every instance on commit; instances also reread on startup, on reconnect and every `reload_interval`. What weir does by itself is not a command: turning off a provider or credential the upstream refuses and bringing it back, the proxy checks and following ward's user events change the database directly, and an admin's catalog sync, which fetches the public catalogs over the network, is audited after it ran. The model calls themselves never go through a command: usage is written asynchronously by the usage writer.

Provider protocols, authentication and quota readers are built in as Go adapters; there is no plugin SDK.

Not built yet: several gateways in one schema and a management gRPC API.

## Development

```sh
make test          # unit tests
make integration   # unit and integration tests against a disposable PostgreSQL in Docker
make sdk-cover     # the SDK's modules, also under OpenAI's and Anthropic's SDKs
make check         # formatting, tidiness, vet and coverage of every module, integration tests included
```

The repository holds three modules that are released: weir itself, with `vX.Y.Z` tags, [`sdk/go`](sdk/go), with `sdk/go/vX.Y.Z`, and [`sdk/go/meter`](sdk/go/meter), with `sdk/go/meter/vX.Y.Z`. `sdk/go/meter` requires `sdk/go` by version, so release `sdk/go` first. `sdk/go/integration` holds tests alone and is never released.

weir needs Go 1.27 and builds against the other Luminyra modules through the workspace's `go.work`, which the Makefile finds by itself; it has to list `./weir`, `./weir/sdk/go` and `./weir/sdk/go/meter`, but not `./weir/sdk/go/integration`, whose `go.mod` names the SDK beside it. A standalone checkout, such as CI, uses the versions in each `go.mod`; `GOWORK=off make check` does the same.

For live reloading, use [Deck's development server](https://github.com/luminyra/deck#develop) with `WEIR_SERVER=http://127.0.0.1:8080 pnpm dev` and weir configured at `/api/weir/` in Deck's `public/config.json`.

Set `WEIR_TEST_DATABASE_URL` to use an existing database instead of Docker; each test gets its own schema.

## API key invalidation

Every authenticated request reads current key and member access from PostgreSQL during admission. A committed revocation takes effect on the next request, even on a replica with a cached secret. Requests already admitted can finish.

PostgreSQL LISTEN/NOTIFY refreshes local secret lookup caches. A notification, reconnect or periodic reload clears the cache even when configuration loading fails. The cache TTL bounds reuse of a secret lookup after a missed notification. No NATS or ward connection is required.

## License

MIT
