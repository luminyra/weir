# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- A model gateway serving the OpenAI Chat Completions, OpenAI Responses, Anthropic Messages and Gemini APIs, with token counting and model lists, keys in any of the four APIs' headers, and errors in the client's API.
- Providers from embedded presets or custom OpenAI- and Anthropic-compatible endpoints, with credentials sealed by AES-256-GCM under a key ID and resealed after a key rotation.
- Routes with priority and weighted strategies, sticky sessions, failover before the first byte, cooldowns from rate limit headers, outlier ejection, a retry budget, per-key request rates, and providers turned off when they refuse their credential.
- Translation between the four APIs through loom, behind one internal adapter.
- Budgets per key, member and project over calendar or rolling windows with toll/budget: reserved before a request, settled at the toll cost, released on failure, and a 429 with `Retry-After` when exceeded.
- Asynchronous batched usage logging into monthly partitions, prices from the database, a toll catalog file or a LiteLLM price list, and Prometheus metrics.
- An admin HTTP/JSON API with an audit log of every change and self-service endpoints for members; changes reach every instance through PostgreSQL notifications.
- `weir serve`, `migrate`, `keygen`, `admin bootstrap`, `admin <resource> <command>`, `usage`, `connect claude-code|codex` with `-undo`, and `version`.
- `pricing.fallback`, the price of models no source prices; without it an unpriced model is refused to keys under a budget. `weir admin models unpriced` and `GET /weir/v1/admin/models/unpriced` list them, and startup and reloads warn of them.
- Shared state across instances: cooldowns in PostgreSQL broadcast on `weir_health`, sticky sessions by weighted rendezvous hashing, and per-key request rates counted with resil's shared limiter on PostgreSQL.
- Passthrough responses and streams name the route the client asked for, through loom.
- Token counting at the upstream's own endpoint (Anthropic, Gemini, OpenAI Responses), translated across APIs, with `POST /v1/responses/input_tokens` and the `X-Weir-Token-Count` header.
- `usage.retention`, which drops old monthly usage partitions.
- Cursor pagination on every admin list, and `-limit`, `-after` and `-all` in `weir admin`.
- `-o table|json` in `weir admin` and `weir usage`, tables by default on a terminal.
- Alerts through hail: provider disabled and recovered, budget thresholds, keys expiring soon, as Standard Webhooks JSON or Feishu, WeCom, DingTalk and Slack messages, managed with `/weir/v1/admin/alerts` and `weir admin alerts`. A Feishu, WeCom or DingTalk bot that answers 200 with an error code counts as a failed delivery and is retried.
- Cloud platform presets: Claude and Gemini on Vertex AI with service account keys exchanged for cached OAuth tokens, Claude on Amazon Bedrock with Signature Version 4 or an API key and its event stream decoded into server-sent events, and Azure OpenAI with deployment URLs or the v1 API. Providers gain `options` for the platform's region, project, resource and API version.
- A prober that tests providers weir turned off for a refused credential, with their free models list or a minimal request, and targets cooling down for an overload or a 403, on a doubling backoff; a provider that works again is turned on for every instance with a `provider.recovered` alert, and a target's cooldown ends everywhere. Providers record `disabled_by` (`auto` or `admin`), and `no_probe` opts one out. Configured under `probe`.
- Model catalog sync: models.dev's metadata and LiteLLM's prices are fetched on a schedule by one instance, stored in PostgreSQL and loaded by every instance, with admin models winning; a failed fetch keeps the last good copy. Changes are logged and optionally sent as `catalog.changed` alerts. `weir admin catalog status|sync|get` and `/weir/v1/admin/catalog`. Configured under `catalog`.
- Metrics for members and error kinds on requests, failed upstream attempts, cooldowns, providers turned off, targets cooling down and probes; a Grafana dashboard and Prometheus alerting rules under `deploy/`.
- Credential pools: a provider holds several credentials, each sealed, labelled, weighted and turned off on its own, managed under `/weir/v1/admin/providers/{id}/credentials` and with `weir admin providers credentials`. Requests pick a credential by weight, sticky sessions keep theirs by rendezvous hashing, and rate limits, refusals and 403s cool down or turn off one credential; overloads still cool the whole target. The prober brings refused credentials back. Usage logs record the credential (`-by credential`), alerts `credential.disabled` and `credential.recovered` name it, and metrics gain `weir_credential_disables_total`, `weir_credentials_disabled` and a `credential` label on upstream errors and cooldowns. `providers test` takes `-credential`.
- Context-window aware routing: weir estimates a request's input tokens and skips targets whose known context window it does not fit (input plus `max_tokens` at 95% of the window), answers 400 in the client's API naming the limit when none fits, and fails over to a target with a larger known window when a provider refuses a prompt as too long.
- Model settings gain `max_output_tokens`. A request without an output limit sent to an upstream that needs one asks for the model's known output limit, capped by the new `gateway.max_output_tokens` and the room left in the context window. `PATCH /weir/v1/admin/models/{name}` and `weir admin models update` change only the settings they name.
- `POST /v1/embeddings` (OpenAI body) and `POST /v1/rerank` (the body Cohere, Jina, Voyage and SiliconFlow share), passed through with the target's model and with the same keys, routing, failover, budgets, usage log and input-token pricing as chat. Routes gain a `kind`, `chat` (the default), `embedding` or `rerank`; chat APIs and `/v1/models` see only chat routes, and a route of another kind is a 404. Providers gain an optional `rerank` endpoint; new presets `voyage`, `jina` and `cohere`, and `siliconflow` gains a rerank endpoint. Probes test embedding and rerank targets with an embedding or a rerank.
- Usage logs record the client's session (`X-Session-Id`, `Session_id` or `X-Claude-Code-Session-Id`). `/weir/v1/admin/usage` and `/weir/v1/me/usage` take `by=session` and `session=`, `/weir/v1/admin/usage/recent` takes `session=`, and `weir usage` takes `-by session` and `-session`.
- The `fastest` route strategy: targets and credentials are ranked by this instance's moving averages of the time to the first token and the streamed output speed, with targets not measured (or not for 10 minutes) tried first and one request in 20 sent to a random target. `GET /weir/v1/admin/routes/{id}/status` and `weir admin routes status NAME` show each target's availability and measurements, and the gauges `weir_target_ttft_seconds` and `weir_target_output_tokens_per_second` export them.
- Quotas: a provider's `quota` source reads each credential's balance and allowance windows (used, limit, renewal) from DeepSeek's, Moonshot's, OpenRouter's and SiliconFlow's documented balance endpoints (on by default for their presets), MiniMax's Token Plan endpoint, a sub2api relay's `/v1/usage`, or any JSON endpoint through configured paths. One instance reads them under the `quota` lease (`quota.interval`, `quota.refresh`, `quota.timeout`), stores them in `provider_quotas` and notifies the others; failed reads are recorded and never block routing. A credential with a spent window, a zero balance or the vendor saying so rests until the window renews, in every instance, with a 429 and `Retry-After` when everything rests. The `quota` route strategy prefers, among credentials under 90% of every window, the one whose decisive window renews soonest. `weir admin providers quota [NAME] [refresh]`, `GET /weir/v1/admin/quota`, `GET /weir/v1/admin/providers/{id}/quota` and `POST .../quota/refresh` show and read them, and `provider.quota_low` (at `alerts.quota_threshold`, once per window) and `provider.balance_low` (under the source's `low_balance`, at most daily) alert.
- Nested routes: a target may be another route of the same kind, chosen as one member by the outer route's strategy, with failover passing through it, up to 3 levels deep. Cycles, missing or mismatched routes and deeper nesting are refused by the admin API and left out at load; a route another targets cannot be deleted or renamed. Usage names the outer route with the provider and model that served, and route status shows `via`.

### Changed

- Token estimates, for budgets, context windows and counting without an upstream, count each image or other base64 blob as 1,600 tokens instead of a quarter of its size.
- Only one instance probes at a time, holding a lease in PostgreSQL (`leases`) for three probe intervals; another takes over when it stops or its lease expires.
- The cost metric is exported as `weir_cost_usd_total`, no longer `weir_cost_USD_total`; the dashboard and the `WeirSpendHigh` rule follow. Update your own queries.

- A provider's credential moved into its pool (`provider_credentials`); the migration keeps existing providers working with a `default` credential, and a provider turned off for a refused credential becomes one whose credential is off. `provider.disabled` now concerns providers an admin turns off and providers without credentials.

### Removed

- `gateway.sticky_ttl`: sticky sessions keep no state.
