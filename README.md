# weir

A model gateway for a team, assembled from the [Luminyra](https://github.com/luminyra) libraries. One binary and a PostgreSQL database give you:

- one endpoint and one key per member for the OpenAI Chat Completions, OpenAI Responses, Anthropic Messages and Gemini APIs, so that Claude Code, Codex, SDKs and editors all point at the same place;
- routes: a model name that clients ask for, served by one or more provider models, with priority or weighted choice, sticky sessions for prompt caches, and failover before the first byte;
- translation between the four APIs when a route's provider speaks another one ([loom](https://github.com/luminyra/loom));
- providers from built-in presets (Anthropic, OpenAI, Gemini, DeepSeek, Moonshot, Zhipu, Bailian, MiniMax, Volcengine, SiliconFlow, OpenRouter, xAI, Mistral, Groq, Ollama) or any OpenAI- or Anthropic-compatible endpoint, with credentials sealed in the database;
- cooldowns from the providers' rate limit headers, outlier ejection, and providers turned off when they refuse their credential;
- spending limits per key, member and project, by day, week, month or a rolling window, reserved before a request and settled at its real cost ([toll](https://github.com/luminyra/toll));
- a usage log of every request with tokens, cost and latency, and Prometheus metrics;
- an admin HTTP/JSON API and a command line. There is no web console.

weir is for a team's own legitimate provider accounts: API keys and enterprise endpoints the team is entitled to use. It does not pool consumer subscriptions and does not disguise its traffic as any client.

## Status

Milestone 0, unreleased. The schema, the configuration and the admin API may change. Build it from the Luminyra workspace:

```sh
make build        # bin/weir
```

## Quickstart

```sh
# a database
docker run -d --name weir-pg -e POSTGRES_PASSWORD=weir -e POSTGRES_USER=weir -e POSTGRES_DB=weir -p 127.0.0.1:5432:5432 postgres:17-alpine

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
| `weir serve -config weir.yaml` | serves; `serve` is the default command |
| `weir migrate` | applies the database schema, weir's and the budget tables; `serve` does it too unless `migrate: false` |
| `weir keygen` | prints a new key for `secrets.key` |
| `weir admin bootstrap [-name ops] [-email ...]` | creates the first admin member and an admin key, straight in the database; refuses when an admin exists |
| `weir admin <resource> <command>` | manages weir over the admin API; `weir admin help` lists the resources |
| `weir usage [-by model] [-from 2026-12-01] [-all]` | shows spending: your own, or everyone's with an admin key |
| `weir connect claude-code\|codex [-undo]` | points a coding tool at weir |
| `weir version` | prints the version |

Commands that call the API read `WEIR_SERVER` (default `http://localhost:8080`) and `WEIR_KEY`, or `-server` and `-key`. Bodies are `-data JSON`, `-f file` (`-` for standard input) or `field=value` pairs whose values are parsed as JSON when they can be, so `rpm=60` is a number and `allowed=["claude-*"]` a list.

## Configuration

The file holds how weir runs; members, keys, providers, routes, model prices and budgets live in the database. `-config` or `WEIR_CONFIG` names the file, and every key can also be set by a `WEIR_` variable: `WEIR_DATABASE_URL`, `WEIR_SECRETS_KEY`, `WEIR_GATEWAY_MAX_ATTEMPTS` and so on. `weir serve -h` lists them. Durations are written like `500ms`, `10s` or `5m`. [examples/weir.yaml](examples/weir.yaml) is a starting point.

| Key | Default | Meaning |
| --- | --- | --- |
| `listen` | `:8080` | the model APIs and the admin API |
| `internal.address` | `127.0.0.1:9902` | `/livez`, `/readyz` and `/metrics`; `internal.disabled` turns it off |
| `database.url` | required | PostgreSQL connection URL; `database.password` adds the password to it; pool sizes as in cask |
| `migrate` | `true` | apply the schema at startup |
| `secrets.key` / `secrets.key_file` | required | base64 32-byte key that seals provider credentials (AES-256-GCM) |
| `secrets.key_id` | `1` | the current key's ID, written into each sealed value |
| `secrets.previous` | | older keys by ID; values they sealed open and are sealed again with the current key at startup |
| `gateway.max_attempts` | `3` | most targets one request tries |
| `gateway.default_max_tokens` | `8192` | output limit for an upstream that requires one, and for budget estimates |
| `gateway.default_rpm` | `0` | requests per minute per key when the key sets none; `0` is no limit |
| `gateway.overload_cooldown` | `10s` | how long a target that answered 503 or 529 is skipped |
| `gateway.rate_limit_cooldown` | `30s` | how long a rate-limited target is skipped when the provider does not say |
| `gateway.max_cooldown` | `10m` | the longest cooldown |
| `gateway.sticky_ttl` | `1h` | how long a session stays on its target |
| `gateway.allow_direct` | `false` | let every key call `provider/model` directly; admin keys always may |
| `gateway.key_cache_ttl` | `30s` | how long another instance may keep accepting a revoked key |
| `gateway.max_body_bytes` | `32 MiB` | largest request body |
| `gateway.dial_timeout`, `response_header_timeout`, `max_idle_conns_per_host` | `10s`, `10m`, `64` | upstream connections |
| `budgets.time_zone` | `UTC` | zone of daily, weekly and monthly windows |
| `budgets.hold_ttl` | `30m` | how long an unfinished request holds budget |
| `budgets.disabled` | `false` | enforce no budgets |
| `usage.buffer`, `batch`, `interval` | `10000`, `500`, `1s` | the asynchronous usage writer |
| `usage.partitions_ahead` | `2` | monthly usage partitions created in advance |
| `pricing.catalog_file` | | JSON array of toll catalog entries; reloads |
| `pricing.litellm_file` | | a copy of LiteLLM's `model_prices_and_context_window.json`, the last fallback; reloads |
| `access_log` | `true` | log every request |
| `log`, `telemetry`, `lifecycle` | | as in sl, obs and srv |
| `reload_interval` | `1m` | how often the database configuration is read again in case a notification was missed |

Sections other than `pricing` take effect at the next start.

## Model APIs

| Path | API |
| --- | --- |
| `POST /v1/chat/completions` | OpenAI Chat Completions |
| `POST /v1/responses` | OpenAI Responses |
| `POST /v1/messages` | Anthropic Messages |
| `POST /v1/messages/count_tokens` | Anthropic token counting: forwarded to an Anthropic provider of the route, else estimated |
| `POST /v1beta/models/{model}:generateContent`, `:streamGenerateContent`, `:countTokens` | Gemini |
| `GET /v1/models`, `GET /v1beta/models` | the routes the key may use, in OpenAI, Anthropic (with `Anthropic-Version`) or Gemini form |

A key goes in `Authorization: Bearer`, `x-api-key`, `x-goog-api-key` or `?key=`, so each SDK works unchanged. Errors, weir's own included, come in the API the client called.

The `model` a client sends names a route, or `provider/model` for direct access. A key's `allowed` list (patterns such as `claude-*`) limits the routes it may use.

When the client's API and the provider's match, the body passes through with only the model replaced; otherwise loom translates the request, the response and the stream. A Responses request that continues a stored response (`previous_response_id`) needs a provider that speaks the Responses API.

## Routing and failover

A route's targets are tried in order of `priority` (higher first), choosing by `weight` within a priority; the `weighted` strategy chooses by weight among all. A sticky route keeps a session on one target while it is healthy; the session is the key plus `X-Session-Id`, `Session_id` or `X-Claude-Code-Session-Id`.

weir moves to the next target only before anything has been sent to the client. What an upstream answer does:

| Answer | Effect |
| --- | --- |
| 429 | the target cools down for as long as `Retry-After`, `anthropic-ratelimit-*-reset` or `x-ratelimit-reset-*` say; next target |
| 503, 529 | short cooldown; next target |
| 401, or 403 for the credential | the provider is turned off, in the database too, with the reason; next target |
| other 403 | the target cools down for `max_cooldown`; next target |
| 404 | next target |
| 408, 5xx, connection errors | counted for outlier ejection; next target |
| 400 and other 4xx | returned to the client; no failover |

When every target is cooling down for a rate limit, weir answers 429 with `Retry-After`. Retries draw on a retry budget, so a failing upstream does not multiply the load. Turn a disabled provider back on with `weir admin providers update NAME disabled=false`.

## Budgets

A budget belongs to a key (`key:<id>`), a member (`member:<name or id>`) or a project (`project:<name or id>`) and has limits in US dollars over `day`, `week`, `month` or a rolling duration such as `5h`. A request is charged to its key, its member and its key's project.

Before a request goes upstream, weir reserves its most expensive outcome: the body at four bytes a token at the input price, plus the request's `max_tokens` (or `gateway.default_max_tokens`) at the output price. The reservation is settled at the real cost when the response ends and released when the request fails. A request that does not fit gets a 429 in the client's API with `Retry-After` when the window will free enough room; a request that could never fit gets none.

## Usage and prices

Every request is logged in `usage_logs`, partitioned by month: member, key, project, route, provider, upstream model, dialects, status, error kind, attempts, input, cache and output tokens, cost, time to first byte and duration. The writer is asynchronous and batched; a full buffer drops records rather than slow requests, and shutdown writes what is left.

A model's price comes from the database (`weir admin models set NAME -data '{"price":{...}}'`), then `pricing.catalog_file`, then `pricing.litellm_file`, trying `preset/model` after `model`. Prices are toll prices: rates in dollars per million tokens by meter, with tiers and service tiers. A request whose model has no price is logged with `unpriced` set and costs nothing against budgets.

## Admin API

Under `/weir/v1/`, JSON in and out, authenticated with a key like the model APIs. `/weir/v1/admin/...` needs an admin key: a key with `admin: true` of a member with role `admin`. Every change is written to the audit log and reaches every instance at once through PostgreSQL `LISTEN`/`NOTIFY`.

| Path | Methods |
| --- | --- |
| `/weir/v1/me`, `/me/keys`, `/me/usage`, `/me/budgets` | GET: the caller's member, keys, usage and budgets |
| `/admin/members`, `/admin/projects`, `/admin/keys`, `/admin/providers`, `/admin/routes` | GET, POST; `/{id}` GET, PATCH, DELETE; `{id}` is an ID or a name |
| `/admin/keys` POST | returns the key once, as `key` |
| `/admin/keys/{id}` PATCH | `{"revoked": true}` revokes |
| `/admin/providers/{id}/test` POST | `{"model": "...", "dialect": ""}` sends a small request to each endpoint and reports status, latency and the reply |
| `/admin/models`, `/admin/models/{name}` | GET; PUT, DELETE |
| `/admin/budgets`, `/admin/budgets/{subject}` | GET with spending; PUT `{"limits": [...]}`, DELETE |
| `/admin/usage` | GET `?by=member\|project\|key\|route\|provider\|model\|day&from=&to=&member=&project=` |
| `/admin/usage/recent`, `/admin/audit` | GET `?limit=` |
| `/admin/status`, `/admin/presets` | GET |

Provider credentials are write-only: the API shows `has_credential` instead.

## Operating

- Run several instances against one database for availability; each reloads on notifications and every `reload_interval`.
- Keep `internal.address` private. `/metrics` exports `weir.requests`, `weir.tokens`, `weir.cost`, `weir.request.duration` and `weir.time_to_first_byte`, labeled by provider and model, plus route, dialects and status on requests and member on tokens and cost.
- Rotate the sealing key by moving it to `secrets.previous` under its ID and setting a new `secrets.key` and `secrets.key_id`; weir seals every credential again at startup.
- Upstream requests use the environment's proxy settings, or a provider's own `proxy`.

## Development

```sh
make test          # unit tests
make integration   # unit and integration tests against a disposable PostgreSQL in Docker
make check         # formatting, tidiness, vet and coverage, integration tests included
```

Set `WEIR_TEST_DATABASE_URL` to use an existing database instead of Docker; each test gets its own schema.

## License

MIT
