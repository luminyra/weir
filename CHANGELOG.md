# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.44.0] - 2027-01-02

Released as `v0.44.0`.

### Added

- `transcription` routes work with Alibaba Cloud Bailian: for a provider of the preset `bailian`, `POST /v1/audio/transcriptions` is translated to DashScope's speech recognition and its answer back, for `qwen-audio-4-asr`, `qwen-audio-3.1-asr-flash` and the other Qwen-Audio-ASR models. Before, they got the 404 of its compatible mode. It answers `json` and `text`; other formats, `stream=true`, files over about 7.5 MiB and recordings over 5 minutes are refused, or go to the route's other targets. See [Speech](README.md#speech).
- Built-in prices of `qwen-audio-4-asr`, by the second of audio, and `qwen-audio-3.1-asr-flash`, by the token.

### Changed

- `POST /v1/audio/translations` on a route with only Bailian targets is refused with a 400, as Bailian has no such API.

## [0.43.0, sdk/go 0.2.0] - 2027-01-01

Released as `v0.43.0` and `sdk/go/v0.2.0`.

### Added

- `GET /weir/v1/admin/usage/recent` takes `project`, `from` and `to`, as does `RecentUsage` of the Go admin client.
- A credential's `balance` starts counting again from the moment of the change when it is sent with a later `since`, for a top-up to the same amount.

### Fixed

- A price or limit set for `preset/model` is charged and applied for that preset's providers. It was kept and shown but never used. If you have such settings, check them before upgrading: requests are charged by them from then on.
- The admin API no longer returns the password in a provider's own `proxy`; it shows `***`. An update that sends the masked URL back keeps the password.
- Linking a Grok subscription refuses a sign-in address that is not `https`, and goes on when xAI does not answer for a moment.

## [sdk/typescript 0.1.1] - 2026-12-31

Released as `sdk/typescript/v0.1.1`.

### Added

- clients: The TypeScript client is on npm: `npm install @luminyra/weir`.

## [0.42.0, sdk/go/meter 0.1.0] - 2026-12-31

Released as `v0.42.0` and `sdk/go/meter/v0.1.0`.

### Added

- `gateway.hosted_tools` lists hosted tools that clients may use though weir has no price for them. Their requests are logged `unpriced`; keys under a budget limit and charging applications may not use them.
- `service_tier` and Anthropic's `speed` are charged at the price's `service_tiers`, by what the provider says it served. The built-in prices of Claude Fable 5.2 and Opus 5.5 have fast mode.
- `ward.self_service_apps` names those of `ward.apps` whose members make model keys for themselves.
- weir asks ward every `ward.check_interval`, 5 minutes by default, about the admins and the machines among its members. It takes the admin right from those who have none of `ward.admin_roles` any more, for their admin keys too, and turns off those whom ward has disabled. It needs `ward.address` and the key of each app in `ward.secret_keys`, and weir warns at the start about an app without one. It changes nobody of an app whose key ward does not confirm as that app's. See [Members and ward](README.md#members-and-ward).

### Changed

- A request that asks for a feature weir cannot price is refused with a 400 and the error kind `unpriced_feature`: hosted tools billed apart from tokens, members that choose other models or providers (`models`, `fallbacks`, `provider`, `plugins` and the like), a dearer service tier or speed the price does not list, `inference_geo`, `background` and xAI's `deferred`. A rewrite rule may still set them, and requests on a caller's own Codex, ChatGPT or Claude account keep all but the last two. A model that such a member names must be one the key may use.
- Budgets reserve on the request as it goes upstream, after rewrite rules, times the answers asked for (`n`, `candidateCount`). A request without an output limit reserves the model's own instead of `gateway.default_max_tokens`, so holds of such requests are larger.
- **Under a budget, weir sets an output limit on a request that has none**, `gateway.max_output_tokens` (32768 by default), when the model can write more, and reserves that much. Answers that need more end at the limit: let clients set one, or raise the setting. A rewrite rule that sets or removes the member turns it off, and one that caps it caps this limit too.
- **At `volcengine`, `bailian` and `siliconflow`, a `max_tokens` that leaves out a model's reasoning no longer bounds what a budget reserves.** Requests that have only that one, those translated from another API included, reserve all the model can write, so small budgets may refuse them: set `max_completion_tokens` where the model takes it, as weir does for a request without a limit. See [Budgets](README.md#budgets).
- A model counts as reasoning when any provider in models.dev says so, not only the first one.
- `web_search` `off` and `reject` also cover the vendors' own ways to ask for a search, such as `enable_search`, Zhipu's and Kimi's tools and Gemini's enterprise search, and search tools in a namespace or an item of `input` in the Responses API.
- Requests nested deeper than 200 levels get a 400.
- **Only admins make keys for themselves by default.** Before, every user of `ward.apps` could, at weir's expense. To keep it for an app of your own staff, name it in `ward.self_service_apps`. Other members get a 403 from `POST /weir/v1/me/keys`, and no `models` from `/me/key-options`. Keys they made before keep working: revoke those that you do not want.

### Fixed

- Searches of Gemini, of OpenAI's search models, which search for every request, and of vendors' own search members are counted and priced.
- An answer that a provider has only queued or deferred has an unknown cost and keeps its reservation, instead of settling as an empty one.
- The estimate for an interrupted answer counts the input of custom tools and the choices beyond the first.
- Usage of other models or tools that a provider reports beside the answer's marks the request `unpriced`.
- Reading a request takes time in proportion to its size, and its web search is looked at only after the key's rate limits.
- The CLI's tables and messages show control characters escaped, as `\x1b`, and never send them to the terminal. `-o json` is as before.
- An admin whom ward no longer lets in, or only to read usage, loses the admin right for their admin keys as well, whichever of `ward.apps` they sign in from. Before, only an app of `ward.admin_only_apps` did this.
- When ward disables or deletes a user, the machines they own that are members of weir are turned off too, with their keys. Migration `0009_ward_owners.sql` keeps the owner. That of a machine that is a member already comes with its next call or the next check.

### Dependencies

- Requires `loom v0.8.0`, `lane v0.8.0` and `tick v0.4.2`. The module `sdk/go/meter` replaces `sdk/meter`.

## [sdk/kotlin 0.2.0] - 2026-12-31

Released as `sdk/kotlin/v0.2.0`.

### Added

- clients: The Kotlin client is a Kotlin Multiplatform library for the JVM, Android and iOS.

### Changed

- clients: **Breaking** in Kotlin: `httpClient` is a Ktor `HttpClient` instead of an `OkHttpClient`, network failures are `kotlinx.io.IOException` (still `java.io.IOException` on the JVM and Android), and Android needs API 26.

## [0.41.0] - 2026-12-31

Released as `v0.41.0`.

### Dependencies

- Require `dove v0.7.0`, `ward/api v0.11.1`, `ward/sdk v0.15.0`.

### Added

- Gateway releases hold the connection of each provider (preset, endpoints, headers, options and proxy), sealed. Migration `0008_gateway_connections.sql` adds it. Publish once after upgrading: earlier releases hold none and work as before.
- Gateway releases have a schema version. Publishing and rollback return 409 while an online gateway cannot read the release, so upgrade the gateways before publishing.
- `GET /weir/v1/admin/gateways` has `reason` and `release_schema` for each node, and a credential has `problem` when weir cannot use it. `sdk/admin` has the same fields.

### Changed

- An edit of a provider's connection or its pool proxy no longer reaches gateways, or takes the provider off them, before the next publication, and a rollback restores the published one. A credential goes only to an address its provider had together with it: one entered after an unpublished change of the address is left out on gateways until you publish.
- A gateway whose reload fails keeps serving its last good configuration, reports `error` with the reason and tries again with backoff. It answered 503 to everything before.
- clients: A request takes at most 30 seconds, in Swift 30 seconds without data, plus the wait of a long poll. TypeScript waited without a limit; set `timeoutMs` for another one.
- clients: The clients are generated from `clients/openapi.json`, which a Go test compares with the handlers. Names and signatures stay.

### Fixed

- One provider credential that does not decrypt no longer keeps every provider from loading. weir leaves it out, reports it and keeps the stored value. When none decrypts, loading still fails.
- clients: Kotlin refuses an enrollment key with a service prefix, such as `berth_enroll_`, as TypeScript and Swift do.

## [sdk 0.2.0] - 2026-12-31

Released as `sdk/v0.2.0`.

### Added

- sdk: `sdk/admin` manages weir from a trusted backend with an administrator credential of its own.
- sdk: `NewMember` serves a member's own profile, keys, budgets and usage, `NewEndUsers` the usage of an end user, and `Client.Usage` an application's usage.

## [0.40.0] - 2026-12-30

Released as `v0.40.0`.

### Added

- Separate control and gateway processes, publish versioned routing snapshots and track gateway state. Keep live draft reloads in standalone mode.

## [0.39.0] - 2026-12-29

Released as `v0.39.0`.

### Added

- Web search with sources and citations for Gemini, Perplexity Sonar and Mistral Conversations.

## [0.38.0, sdk/meter 0.1.1] - 2026-12-29

Released as `v0.38.0`, `sdk/meter/v0.1.1`.

### Dependencies

- [`weir`](https://github.com/luminyra/weir/compare/v0.37.0...v0.38.0) updates its Go module dependencies, including `memo v0.9.4`, `obs/otelcask v0.1.6`, `obs/oteldove v0.4.0`, `seal v0.11.0`.
- [`sdk/meter`](https://github.com/luminyra/weir/compare/sdk/meter/v0.1.0...sdk/meter/v0.1.1) updates its Go module dependencies, including `codec v0.7.1`, `conc v0.6.0`, `resil v0.8.1`.

### Removed

- **Breaking: signing in with a password and console sessions.** Members sign in at [ward](https://github.com/luminyra/ward), or use an API key. `POST /weir/v1/auth/login`, `POST /weir/v1/auth/logout`, `PUT /weir/v1/me/password` and `PUT /weir/v1/admin/members/{id}/password` answer 404, the `__Host-weir` cookie and the `X-Weir-Console` header mean nothing, and `GET /weir/v1/me` no longer has `password`. `GET /weir/v1/auth/methods` stays and always says `"password": false`. Before upgrading a weir without ward, make sure that an admin has an admin key: one who only has a password is locked out afterwards, and `weir admin bootstrap` refuses when an admin exists. `weir admin keys create member=NAME name=admin admin=true` makes one.

  The configuration does not change, `ward.console_app` included. Neither does the database: the tables `console_passwords` and `console_sessions` stay, unused, so that v0.37.0 runs on it again after going back. A later release drops them.

## [0.37.0] - 2026-12-29

Released as `v0.37.0`.

- Resolve a linked application by Ward issuer and app ID in the administration API.

## [0.36.0] - 2026-12-28

Released as `v0.36.0`.

### Changed

- The standalone `web/` directory has been removed. Use the [weir management pages in Deck](https://github.com/luminyra/deck/tree/main/modules/weir).

## [0.35.0] - 2026-12-27

Released as `v0.35.0`.

### Added

- Applications with end-user tracking can send `X-Weir-Resource` alongside `X-Weir-End-User`. Filter `/weir/v1/me/end-users/usage` by both to see usage across keys and sessions. Migration `0006_usage_resource.sql` adds the resource to usage logs. Older records have no resource.
- An optional `resources:<application>` budget gives each end user a separate allowance for each resource. The usage endpoint reports the resource's daily limit when configured.
- **When ward deletes an app, weir turns off what it has of it**: the callers linked to it, and the members of its users with their keys. The usage stays. It hears of it over NATS with `ward.events`, through a new durable consumer, `<ward.events.group>-apps` on `ward.events.*.app.>`, or by a webhook of ward's configuration, and needs a ward that sends `app.deleted`. NATS permissions that name weir's consumers need the new one. There is nothing to configure and no database change; apps deleted before are not found by it.

## [0.34.0] - 2026-12-27

Released as `v0.34.0`.

### Changed

- Web console: applications are called callers, so that they are not taken for the apps of ward. Their addresses and the API keep their names.
- Web console: a provider, a route, a model and an application open in a dialog over the list, each with an address of its own. The list keeps its filters and its place.

## [0.33.0, sdk/meter 0.1.0] - 2026-12-27

Released as `v0.33.0`, `sdk/meter/v0.1.0`.

The schema changes: `0002_cost_status.sql` and `0003_usage_pending.sql` add `usage_logs.cost_status` and `cost_may_be_low`, `applications.durable_usage` and the table `usage_pending`. weir migrates at startup, or `weir migrate` does. The first fills in the status of the requests logged before and locks `usage_logs` meanwhile, for reads and writes, about 5 seconds per million rows; requests go on, and their usage is written afterwards. `0005_ward_deletions.sql` adds the table `ward_deletions`, filled from the audit log. The migrations start from the schema of v0.32.0: a database of v0.29.0 to v0.31.0 first takes the statements given under v0.32.0. v0.32.0 runs on the new schema, so going back to it needs no change to the database, but it stores no usage before an answer ends and refuses no model without a price: charge nobody by usage while it runs. `0004_audit_filters.sql` adds three indexes to `audit_log`, and holds back changes made through the admin API while it builds them.

An instance opens up to nine more database connections (`usage.durable_connections`) once an application charges for its usage.

### Added

- `weir admin members readmit NAME confirm=true`, `POST /weir/v1/admin/members/{id}/readmit` and *Let in again* in the console take back a deletion that was a mistake, such as `weir user delete -yes` against a ward restored from an old backup: once ward says that it has the user and has not disabled them, weir forgets the deletion and turns the member on. Revoked keys stay revoked. Members say `ward_deleted` while weir takes their user for deleted. See [Members and ward](README.md#members-and-ward).
- `weir user delete APP [ID...] [-yes]` finds the members whose user or machine ward deleted without weir hearing of it, and with `-yes` turns them off and revokes their keys, as the event would have. It asks ward with the app's key in `ward.secret_keys`.
- The console can be embedded in [deck](https://github.com/luminyra/deck), one console for all services: `web/` is a package that exports its pages and a card for deck's first page. By itself it works as before.
- The console shows an application that is linked to an app at [ward](https://github.com/luminyra/ward) with the icon that the app has there, and the app's name on its page. An application's name stays weir's own. It reads them from the browser, at ward's public `/oauth2/apps`, and keeps them for a minute; while ward is out of reach, or is one without icons, the letters of the name stand there as before. The console's `Content-Security-Policy` needs ward's origin in `img-src`, beside `connect-src`; the nginx image does that by itself.
- A Go SDK for applications that charge their users, `github.com/luminyra/weir/sdk`, package `weir`: `Transport` sends each model call with a trace of the application's own, under the vendors' SDKs or any HTTP client, and `Client.Costs` reads what the calls of a trace cost, in exact amounts, with an error of its own for each way of not knowing it. `github.com/luminyra/weir/sdk/meter` makes it the meter of `till/sdk/usage`. Both are modules of their own, tagged `sdk/vX.Y.Z` and `sdk/meter/vX.Y.Z`.
- `/weir/v1/app/costs/{trace_id}` says in `withheld_cost` how much of the cost is of requests that ended as `usage_unavailable`, also of those beyond the 100 it lists, and its 404 for a trace without requests has the reason `WEIR_TRACE_NOT_FOUND`, which tells it from the 404 of a gateway or of an older weir. The SDK needs both: replace weir before the first application uses the SDK. It takes no change to the database or the configuration.
- `durable_usage` of an application, off by default: usage is stored before the client gets the end of an answer, and a request under way when weir is killed is logged as `interrupted` instead of going missing. See [Charging your users](README.md#charging-your-users).
- When the client of such an application leaves early, weir reads the answer on for its exact usage, for up to `usage.linger_timeout` (30 seconds) and, at once, `usage.linger_limit` (100) answers of an application, `usage.linger_limit_per_user` (5) of an end user or of a key without them, and half of a credential's slots. Beyond that it estimates, logs it and counts it in `weir_linger_refused_total`. The estimate guesses the reasoning a model was seen to do without showing it, by its time and the measured speed of the target, or `usage.unseen_tokens_per_second` (100), up to `usage.unseen_token_limit` (10000) tokens.
- Such an application is refused models without a full price. `weir admin models unpriced` and the console also list those whose price is incomplete, as `partial`, and say in `refused` what such an application is refused: also searches, transcripts in plain text, bare audio or image edits alone.
- `cost_may_be_low` marks an estimated cost with a part nobody saw, reasoning that was not shown or a whole answer that never came: left out, or guessed for an application that charges for its usage.
- Every answer names the trace weir recorded in `X-Weir-Trace-Id`.
- `cost_status` of a request, `exact`, `estimated` or `unknown`, in the usage log, the CLI and the console, and `estimated_cost` and `unknown_requests` in usage summaries.
- The ward role `weir.usage.read` (`ward.usage_roles`) reads the usage of its own application, and the cost of its requests by trace ID, from `/weir/v1/app/usage` and `/weir/v1/app/costs/{trace_id}`, and nothing else.
- `credential.out_of_credit` alerts, at most once a day for each credential and model, when a vendor answers 402: the account has no credit left, or no billing for the model. `weir_cooldowns_total` and `weir_targets_cooling` have the reason `out_of_credit`, the usage log and the routing history name it, and `WeirOutOfCredit` in the Prometheus rules fires on it.
- `ward.admin_only_apps` names those of `ward.apps` that let in only users with one of `ward.admin_roles`, such as one app that the operators of several services share. Anybody else from it gets the 403 that `ward.member_roles` gives, and no member is made. It is empty by default, which changes nothing. See [An app shared by several services](README.md#an-app-shared-by-several-services).
- `/weir/v1/admin/audit` takes `actor` (a member's ID or name), `action`, `resource`, `from` and `to`; without them it lists the whole log as before. `weir admin audit -query 'actor=alice&action=delete'` passes them on.

### Changed

- **Breaking:** `ward.secret_keys` takes only keys that read, `rk_`, which ward makes since 26 December 2026: weir looks users and machines up with them and does nothing else. With a full key, `sk_`, which could give a user of the app any role, weir does not start, and `weir check` fails and names the app. A weir of before that change takes `sk_` alone. To replace one without a configuration that only one of the two takes: go to the commit "Take ward keys that only read" first, which takes both; make a read-only key at ward, put it in place of the full one and restart weir; go on to this version; then revoke the full key.
- **Breaking**, for those who read ward's events from NATS: weir reads `ward.events.*.user.>`, as a ward that puts the app in its subjects publishes them, through a new durable consumer. To miss none of its events: replace ward first; wait until ward has sent all it had staged before (`SELECT count(*) FROM event_outbox WHERE sent IS NULL AND dead IS NULL` in ward's database was 0 once since the new ward started); let the old weir handle what waits on its old durable; and replace weir then, within the time that ward's stream keeps events, 7 days by default. The new durable begins at the start of the stream. Delete the old one, whose filter is `ward.events.user.>`, afterwards. Webhooks go on with either.
- The web console is teal until another color is picked, so that one sees which console it is. The crumbs stand in the top bar.
- The console's audit log can be narrowed to an actor, an action, a resource and a range of days, and says what changed in words, with the raw JSON a click away. The alerts page names the events of an endpoint instead of listing their codes. In Chinese a provider is 供应商 and what is off 已停用 everywhere. An older weir ignores the filters: replace weir before the console.

### Fixed

- A request whose client left, or whose provider broke off, was logged and charged to budgets at no cost, or at that of what the provider had reported by then. It now costs its input and the output received, as an estimate. So does an answer whose provider reports no usage. A request that never reached the provider costs nothing.
- Speech and transcription whose provider reports tokens, of a model priced by the second or the character, are charged by that price instead of not at all.
- The measured output speed of a target, which the `fastest` strategy and `weir_target_output_tokens_per_second` use, no longer counts reasoning that was done before the first word and never shown, which made such models look many times faster.
- The usage page shows what a request priced by `pricing.fallback` cost, as an estimate, instead of only that the model has no price.
- A 402 from a vendor moves on to the next credential or target and rests the credential for that model, as a 403 does, instead of going to the client while every further request met the same refusal. The credential keeps serving its other models. The prober brings it back once the account is paid for. While every candidate is out of credit, weir answers 402 itself, without `Retry-After`.
- After a restart of PostgreSQL the first requests no longer fail with an internal error: weir does not use a pooled connection that the server has closed, with the driver of `cask/postgres`, and begins a transaction again when its connection is lost meanwhile.

### Security

- `weir check` asks ward whether each key in `ward.secret_keys` is its app's and only reads, and names the app of one that is not. Until now it looked at the prefix alone, and passed the key of another app or a made-up one. It fails, with an error of its own, when ward does not answer; without keys it still connects to nothing.
- An application can be linked to a ward app only with that app's own key in `ward.secret_keys`, by ward's word. Until now any key that ward takes would do. Existing links stay.
- `readmit` let in again whom ward has disabled, and a member could end up on when ward disabled the user at the same moment: the event found the member off and left no trace. weir now refuses whom ward has disabled, and every word of ward's that it disabled or deleted somebody makes a `readmit` that was under way start over. No version with `readmit` before this one may serve. The database does not change.
- A user or a machine that ward deleted could be back in weir with keys that work. An event about them, a sign-in or an admin's change of the member at the same moment wrote the whole member, and with it that they were on; and an access token from before the deletion made a member again where there was none. Events and sign-ins now write only what they bring, and only to a member who is on; an admin's change locks the member; a deletion is remembered for good; and a key is made only while its member is on, checked in the same transaction. For a member who is turned off, making a key, moving one to them and lifting its revocation answer 400. An admin still turns a member on with `disabled=false`. Members that were turned on again this way before stay so until `weir user delete APP -yes`: run it without `-yes` first.
- When ward disables or deletes a machine, weir turns off its member and revokes its keys, as it does for a user. Until now the keys went on working. Over NATS it hears of machines through a second durable consumer, `<ward.events.group>-machines`; a webhook of ward's for weir has to take the `machine.*` events too.
- An error about the configuration no longer quotes a value that is malformed or lacks its quotation marks, which may be a secret, and one about `ward.events.url`, `catalog.models_dev_url` or `catalog.litellm_url` does not quote the address, which may hold a password. Each still names the setting or the line.
- **Breaking:** `telemetry.otlp_endpoint` must be `host:port` or a gRPC target such as `dns:///collector:4317`; one with `http://`, `https://` or a password is refused at the start, without quoting it. A `ward.events.url` needs a scheme or a port, as in `nats://nats` or `nats:4222`: a password in its place was looked up as the name of a server, and the log told it.
- `weir check -config weir.toml` validates the configuration and the key of `secrets`, and exits, as the other services do. It finds a malformed `ward.events.url`, such as a host name alone, and a wrong `telemetry.otlp_endpoint`; so does the start, before it connects to anything.

## [sdk 0.1.0] - 2026-12-27

Released as `sdk/v0.1.0`.

### Added

- sdk: the module `github.com/luminyra/weir/sdk`: `Transport` gives model calls a trace of the application's own, and `Client.Costs` reads what they cost.

## [0.32.0] - 2026-12-24

Released as `v0.32.0`.

The schema changes in place (pre-1.0, one `0001_init.sql`). Recreate the database of an instance that ran an earlier version, or stop weir and run this on the database of v0.29.0 to v0.31.0, whose schema is the same; the last statement records the new checksum of `0001_init.sql`, without which weir refuses to start. The columns are added without rewriting the table, to `usage_logs` and with it to every monthly partition; the index is built on each partition, which reads them once and holds nothing yet:

```sql
ALTER TABLE keys ADD COLUMN end_users BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE usage_logs ADD COLUMN end_user TEXT COLLATE "C" NOT NULL DEFAULT '';
CREATE INDEX usage_logs_end_user ON usage_logs (application_id, end_user, created_at) WHERE end_user <> '';

UPDATE cask_migrations SET checksum = 'e9b7f595b539c8129e55323141a7bf33d6820a4a9c38fcf0a654dd62267bd9b1' WHERE version = 1;
```

### Added

- Usage by an application's own end users. A key made with `end_users: true` is the application's own: it names the end user each request is for, in the header `X-Weir-End-User`, which no provider gets, or in the API's own field (`safety_identifier`, `user`, `metadata.user_id`), which is forwarded as before. `GET /weir/v1/me/end-users/usage` tells the application what they used, by end user, day or model; `/weir/v1/admin/usage` takes `by=end_user` and `end_user=` within an `application`, `/weir/v1/admin/usage/recent` takes `end_user=`, and `weir usage` takes `-end-users` and `-end-user`. On keys without it, which all existing keys are, nothing changes: what they name is ignored.
- The console's `config.json` takes a `look_domain`, such as `example.com`: the language, the scheme and the theme color picked in one console below it are then those of all, and so are the first two when picked on the login page of a ward with the same `look_domain`. Without it nothing changes. An older console ignores it.
- The console draws where requests go: the routes page as a flow from the names clients ask for through upstream models to providers, with shares and the order of backups; each route's page down to its credentials as they stand now, and who served it in the last two weeks.

### Changed

- The overview begins with requests, cost, failures and the median duration, each with its trend and its change from the range before, and shows the days by provider and who spends the most. The usage page has the same figures, and a ranking that leads on to each entry.
- Problems of the service and refusals of vendors are told in the language of the console, with what to do; the original words are a click away.
- The edges of fields and buttons in the web console are lighter and alike, and darken when pointed at or when the system asks for more contrast; a field, its label and the button beside it line up. Days are picked from the calendar that all consoles share, which works from the keyboard.
- The language, the theme color and the scheme are three buttons in the console's top bar. The user menu no longer has them, and on a phone it shows the picture alone.

### Fixed

- An application can be linked to an app of the ward that `ward.issuer` names when that is an `http` URL under `.localhost`, such as `http://auth.localhost:8080`, as on a platform that runs on one machine. weir took such an issuer in its configuration but refused it in the link.
- `http` to an IPv6 address whose zone ends in `.localhost`, such as `[2001:db8::1%25x.localhost]`, is no longer taken for this machine, in the configuration either.
- The console takes over a language and a scheme from its address only when they come with the answer to its own sign-in.
- What the console says about a sign-in at ward that failed is in the language of the page.
- The page of a provider whose preset has no address of its own, such as Bedrock or a custom one, opens again.

## [0.31.0] - 2026-12-23

Released as `v0.31.0`. The schema is unchanged. Only the console changes; deploy it again.

### Changed

- The console has a new look, the one Luminyra's consoles share: white cards on a cool page, in light and dark, with blue for what is pressed, selected or linked. Its shell, tables, forms and dialogs come from `@luminyra/console`. The language and the scheme can also be picked on the sign-in page, and go to ward's and back.
- The overview is shorter: requests, cost, failure rate and median duration in one line, now over the whole range; what needs doing, from problems of the service, providers and credentials that are off, and budgets and allowances running out, each with a link to where it is done; where the requests went; and the busiest routes. Each block is read by itself, so a slow or failed one, such as the providers' allowances, says so in its place and holds up none of the others.
- The usage page has three tabs. **Breakdown** has usage by member, model and the rest, per day and as a table; **Trends** has the charts per day that were on the overview, now for a member, an application or a project too: requests and failures, cost, durations, cost by provider or model, and the cache; **Latest requests** has the distribution of durations, why requests failed, when they come, and the log.
- Charts appear at once rather than drawing themselves in, and the quiet bars are darker in the light scheme.

### Fixed

- A list that could not be read says why in place of its rows, and no longer also says that it is empty.
- In the user menu, the arrow keys reach the theme colors.
- A detail page has its heading while it loads.
- A quick second click on the button of a dialog or a form no longer sends it twice.
- A chart of the usage page that could not be read says why, instead of that there were no requests, and one that is loading no longer says so either.
- A provider, a route or an application that cannot be read has its heading and the reason.
- `pnpm dev` serves the console again: it failed on the shared package's dependencies.

## [0.30.0] - 2026-12-23

Released as `v0.30.0`. The schema is unchanged. Only the console changes; deploy it again.

### Changed

- The console has the ticket look of ward's console, from `ticket.css` of `@luminyra/theme`: the way around it on a blue field, the page on a white sheet torn along the perforation, and tickets for the overview, the figures, providers, routes, models, applications and your account. The sign-in page is the same ticket, with weir's drawing on its stub. Pages, fields and permissions are the same.
- Tables fit their page from 1024 pixels up: a narrow one leaves out its lesser columns, which the row's own page or its editor shows, and a row's actions are one edit button and a menu on every list.

### Fixed

- Dates and times follow the console's language when it is changed, without a reload; some stayed in English.
- The edge of the sidebar lines up with the page.
- Loading placeholders show again.
- Screen readers get one main landmark, names for the folded sidebar's links, the date pickers, the lists of choices and the action columns, and the confirming button and field errors are legible in both schemes.

## [0.29.0] - 2026-12-23

Released as `v0.29.0`.

The schema changes in place (pre-1.0, one `0001_init.sql`). Recreate the database of an instance that ran an earlier version, or stop weir and run this on the database of v0.27.0 or v0.28.0, whose schema is the same; the last statement records the new checksum of `0001_init.sql`, without which weir refuses to start:

```sql
ALTER TABLE routes DROP CONSTRAINT routes_kind_check;
ALTER TABLE routes ADD CONSTRAINT routes_kind_check CHECK (kind IN ('chat', 'embedding', 'rerank', 'transcription', 'speech', 'image'));
ALTER TABLE usage_logs
	ADD COLUMN image_input_tokens BIGINT NOT NULL DEFAULT 0,
	ADD COLUMN image_output_tokens BIGINT NOT NULL DEFAULT 0,
	ADD COLUMN input_images BIGINT NOT NULL DEFAULT 0,
	ADD COLUMN output_images BIGINT NOT NULL DEFAULT 0;

CREATE TABLE safety_policies (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	disabled BOOLEAN NOT NULL DEFAULT FALSE,
	check_request BOOLEAN NOT NULL,
	check_response BOOLEAN NOT NULL,
	word_lists JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(word_lists) = 'array'),
	detectors JSONB NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(detectors) = 'object'),
	moderation TEXT NOT NULL DEFAULT '' CHECK (moderation IN ('', 'log', 'block')),
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX safety_policies_name ON safety_policies (lower(name));
ALTER TABLE applications ADD COLUMN safety_policy UUID REFERENCES safety_policies (id);
ALTER TABLE routes ADD COLUMN safety_policy UUID REFERENCES safety_policies (id);
ALTER TABLE usage_logs ADD COLUMN safety JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(safety) = 'array');

CREATE TABLE mcp_servers (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	url TEXT NOT NULL,
	enabled BOOLEAN NOT NULL DEFAULT FALSE,
	token TEXT NOT NULL DEFAULT '',
	headers TEXT NOT NULL DEFAULT '',
	timeout_ms INTEGER NOT NULL DEFAULT 0 CHECK (timeout_ms BETWEEN 0 AND 600000),
	max_result_bytes BIGINT NOT NULL DEFAULT 0 CHECK (max_result_bytes >= 0),
	rpm INTEGER NOT NULL DEFAULT 0 CHECK (rpm >= 0),
	log_arguments BOOLEAN NOT NULL DEFAULT FALSE,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX mcp_servers_name ON mcp_servers (lower(name));

CREATE TABLE mcp_grants (
	server_id UUID NOT NULL REFERENCES mcp_servers (id) ON DELETE CASCADE,
	application_id UUID NOT NULL REFERENCES applications (id) ON DELETE CASCADE,
	tools JSONB NOT NULL CHECK (jsonb_typeof(tools) = 'array'),
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (server_id, application_id)
);
CREATE INDEX mcp_grants_application ON mcp_grants (application_id);

CREATE TABLE mcp_calls (
	id UUID PRIMARY KEY,
	created_at TIMESTAMPTZ NOT NULL,
	application_id UUID,
	member_id UUID,
	key_id TEXT NOT NULL DEFAULT '',
	server TEXT NOT NULL DEFAULT '',
	tool TEXT NOT NULL,
	outcome TEXT NOT NULL,
	request_bytes BIGINT NOT NULL DEFAULT 0,
	result_bytes BIGINT NOT NULL DEFAULT 0,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	trace_id TEXT NOT NULL DEFAULT '',
	client_ip TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	arguments TEXT NOT NULL DEFAULT '',
	safety JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(safety) = 'array')
);
CREATE INDEX mcp_calls_created ON mcp_calls (created_at);

DROP INDEX usage_logs_credential;
CREATE INDEX usage_logs_credential ON usage_logs (provider, credential, created_at) INCLUDE (cost) WHERE cost > 0;

UPDATE cask_migrations SET checksum = '02ec2e6e9b3954a29ce4932068271097d7770800988448e1f1b285a58c7cc91c' WHERE version = 1;
```

### Added

- Image generation and edits: `POST /v1/images/generations` and `POST /v1/images/edits` (a multipart form or JSON), for routes of the new kind `image`, with failover, limits, budgets, the usage log and streamed partial images. weir asks each vendor only for the image APIs it documents. Images are priced by the new meters `image_input_tokens` and `image_output_tokens`, or per image by `images` and `output_images`; OpenAI's current image models have built-in prices. `weir usage` and the console show images.
- Content safety: policies, assigned to applications and routes, that check the text of requests and answers against word lists and detectors of emails, phone numbers, Chinese ID numbers, bank cards and API keys, and log, mask or block a match, in streams too. The usage log records what was found, never the text. `[safety.moderation]` optionally sends requests to an endpoint in OpenAI's moderations format; it is off by default. `/weir/v1/admin/safety-policies`, `weir admin safety-policies` and the console manage them.
- MCP gateway: `/mcp` offers the tools of registered Model Context Protocol servers, in revision 2026-07-28 and the three before it, to the applications they are granted to, named `<server>__<tool>`. Servers have sealed credentials, a timeout, a size limit and a rate limit, and must be public HTTPS endpoints unless `mcp.allow_private_networks` is set. Calls are logged without arguments by default. It is off until `mcp.enabled` is set, and so is each server until it is enabled. `/weir/v1/admin/mcp-servers`, `/weir/v1/admin/mcp-calls`, `weir admin mcp-servers`, `weir admin mcp-calls` and the console manage it.
- `GET /weir/v1/admin/status` reports `mcp`, whether the MCP gateway is on.
- The SQL statements of budgets are traced and measured like the other statements: about a dozen spans a budgeted request, however many budgets it has, inside its trace and so sampled with it. The sweep of expired holds is the job `budgets.sweep`, one trace a run.

### Changed

- ward's events are consumed over one NATS connection that weir opens at the start and keeps, with dove/nats's `Subscriber`, instead of a new connection each time the consumer stopped. A missing or deleted stream is logged as `fetch failed` and a new subscription as `subscribed`, in place of weir's own messages; change log alerts that match those. The durable and its subjects are the same.
- `ward.issuer` and `ward.jwks_url` refuse URLs with user information or over 2048 bytes.
- The background jobs run on tick's scheduler and are counted by `tick.runs`, `tick.run.duration` and `tick.run.delay` with the job's name as `tick.job`. Their times are aligned to the clock, so instances refresh at the same moments instead of an interval after their own start, and a panic fails one run instead of the process. Runs of `maintenance`, `keys.expiry`, `catalog.sync` and `proxy.check` are traced by oteltick, and a failed `catalog.sync` or `proxy.check` is logged by tick.
- `weir admin` refuses arguments and flags that its command does not use, such as `members get alice bob`, `members get alice -limit 5` or `usage fly`, instead of ignoring them.
- The index that sums a credential's spend holds the cost, so spend caps and balances are read from the index alone.

### Fixed

- An event of ward's whose data does not have the form of its type is dropped with a log entry instead of redelivered without end (ward/sdk).

## [0.28.0] - 2026-12-23

Released as `v0.28.0`. The schema is unchanged.

### Changed

- With ward, the console opens at ward's login page instead of a sign-in page of its own, so that members sign in in one place. Signing in with a password or a key, such as the bootstrap admin key, is at `#/sign-in`, which also shows after a sign-in at ward failed. Rebuild and deploy the console.

### Fixed

- Switching the console between light and dark no longer inserts a `<style>` that its Content-Security-Policy blocks.

## [0.27.0] - 2026-12-23

Released as `v0.27.0`. The schema is unchanged.

### Changed

- The console's default theme color is a clear blue, shared with ward's console, in place of butter yellow, which stays among the colors to pick. A browser where another color was picked keeps it; the ocean preset is now the blue. Rebuild and deploy the console.

## [0.26.0] - 2026-12-22

Released as `v0.26.0`. The schema is unchanged.

### Added

- The web console signs members in at ward: a button on the sign-in page, single sign-on, tokens renewed while the tab is open, and a sign-out that goes through ward. Someone ward knows but weir turns away sees why and can sign out. The ward app needs the console's address as a redirect URI and its origin as an allowed origin, and the nginx image takes ward's origin as `WEIR_WARD`.
- `ward.console_app` names the ward app the console signs in with, the first of `ward.apps` by default, and `GET /weir/v1/auth/methods` tells the console how members sign in.
- Members set the models, expiry and rate limits of the keys they make for themselves, and pick the ward organization a key is for. `GET /weir/v1/me/key-options` lists what they may choose.
- The console links applications to ward apps and projects to ward organizations, edits a project's description, and sets a route's web search mode.

### Changed

- While ward signs members in, weir refuses to change the role of a ward user, which the user's next call used to undo. The console no longer offers it, nor adding members by hand, and marks the members that come from ward.
- The console offers no key creation to someone signed in with a key, which weir always refused.

### Fixed

- Labels in a console dialog could point at a field of the same name on the page behind it, such as Name when creating a key on the account page.

## [0.25.1] - 2026-12-22

Released as `v0.25.1`. The schema is unchanged.

### Fixed

- OpenAI's 12-hour cache writes are charged their own rate, 2.5 times the input rate instead of 1.25 times (loom v0.7.1, toll v0.4.6). They count as `cache_write_1h_tokens`, the meter of a provider's long cache lifetime, for which the built-in GPT prices and prices synced from LiteLLM now have rates. A GPT price you entered yourself needs that rate too; without it these writes are logged as unpriced.
- Requests translated to Claude no longer fail with status 400 for `temperature`, `top_p` or `top_k` on Claude 4.7 and later, or for a `tool_choice` that forces a call on Opus and Sonnet 5.5 and later and Fable and Mythos 5.1 and later. The sampling settings are left out, and the model chooses whether to call the tool. Requests that Claude clients send in Claude's own format are passed on unchanged.
- A forced web search on those models no longer fails with status 400: the model decides whether to search, and `require_evidence` rejects an answer without one.

## [0.25.0] - 2026-12-22

Released as `v0.25.0`. The schema is unchanged.

### Added

- The web search extension takes `accept_direct` with `force`: a non-streaming request then keeps an answer that the model gave without searching, instead of failing. It conflicts with `require_evidence`.

### Changed

- A request that Zhipu's content filter rejects (code 1301) is answered with status 400 and the code `content_restricted`, whether Zhipu reports it with a 400 or inside a 200, and no other target is tried. weir logs the code and the filter categories, never Zhipu's message.
- A failover to a target dearer than the first reserves the difference on the budgets before it is called. A target whose estimate does not fit is skipped (routing reason `budget`), and when no other target answers the client gets the budget's 429. Before, only the first target's estimate was held, so a failover could spend past a limit.

- Requests translated to Claude choose the thinking settings by the model: Claude 4.6 and later get adaptive thinking with an effort, which the newest models require, and JSON schemas go out as `output_config.format`. The effort a Claude client sets reaches other vendors, with `xhigh` and `max` as `high`; they used to get `medium`.
- The `http.server.*` metrics no longer carry `server.address` and `server.port`, which came from the client's `Host` header; dashboards that group by them need updating. Client spans record query values as `REDACTED`.

### Fixed

- Usage is counted in full, so costs may rise to what providers bill: one-hour Claude cache writes in streams keep their price instead of the five-minute one, cache writes that the Responses API reports are charged as such, and the reasoning tokens xAI reports apart count as output.
- A Responses stream with an item weir does not know, such as a `tool_search_call`, keeps its usage and no longer ends with a second, failed event.
- A settlement no longer loses a deadlock against the sweep of expired holds, which left its cost out of the budgets.
- An alert receiver whose error message holds NUL or invalid UTF-8 is retried with backoff instead of every few seconds.
- A request whose `max_tokens` is so large that its estimate overflows no longer passes its budgets with nothing reserved; it is refused as over budget.
- An error that a provider reports in a body with status 200 counts like the status it stands for: a rate limit cools the credential down and another target answers, and a refused request returns the provider's 4xx. It reached the client as an empty, successful answer.
- weir no longer stops when its consumer of ward's events does, such as when NATS refuses the credentials during a rotation or the stream is made anew: it logs the error and subscribes again while it keeps serving.
- An event of ward's whose handling fails is retried until it succeeds, up to 5 minutes apart. It was dropped after ten attempts, so a database outage of a minute could leave the keys of a disabled user working.
- Alert deliveries no longer record the endpoint's URL in a span; the path or query of a chat webhook is its secret. The delivery span remains.
- The access log records the client that a proxy in `trusted_proxies` names, as documented, instead of the proxy.
- Stopping waits for the work a request leaves behind, such as budget alerts, disabled credentials and response bindings, instead of dropping it; a panic in it is logged.
- Kimi web search asks once more for a search when the model skips a forced one, instead of failing the request at once.
- A rate limit during a web search loop cools the credential down, and every 429 weir passes on has a `Retry-After` that covers the cooldown.
- One usage record that PostgreSQL refuses no longer blocks usage logging. Text from clients and providers is stripped of NUL and invalid UTF-8 before it is written, and a logged model name is at most 512 bytes; a record refused all the same is dropped alone, counted and logged, instead of holding up its batch and every record after it until they were lost.
- Headers and provider messages are cut between characters, never inside one. A long non-ASCII message could keep a refused credential from being recorded as disabled.
- A web search loop (Kimi, DeepSeek) that fails after its first call records and charges the calls it completed, also when another target answers in the end.
- Members other than admins no longer read a provider's own message when a web search loop fails or a provider reports an error in a successful response; as elsewhere, they get a generic error.
- A request is no longer answered with a queue timeout (429) when a paced credential was skipped and another target then rejected or failed it: the client gets that target's outcome.
- A request body over the limit is recorded with status 413, as it is answered, instead of 400.

## [0.24.1] - 2026-12-21

Released as `v0.24.1`. The schema is unchanged.

### Changed

- A disabled alert endpoint can be sent a test again (`weir admin alerts test`, `POST /admin/alerts/{id}/test` and the console's Send test), so that an endpoint is configured, tested and then enabled. A test is not an alert; disabled endpoints still get no alerts.

## [0.24.0] - 2026-12-21

Released as `v0.24.0`. The schema changes in place (pre-1.0, one `0001_init.sql`): `alert_endpoints.disabled` becomes `enabled`, default false. Recreate the database of an instance that ran an earlier version.

### Changed

- Breaking: every alert endpoint has an explicit `enabled` switch, off by default. `[alerts] disabled` is replaced by `[alerts] enabled` (env `WEIR_ALERTS_ENABLED`), and each `[[alerts.endpoints]]` takes `enabled`; configurations that send alerts must add `enabled = true` to both. While alerts are off, or an endpoint is disabled, nothing is sent to it and its URL and secret are not checked, so a stale or half-filled endpoint no longer stops weir at startup. An enabled endpoint is checked as before.
- Breaking: alert endpoints in the database and the admin API carry `enabled` instead of `disabled`, false unless set; a disabled endpoint is sent no alert and no test (`/test` answers 400). `weir admin alerts enable <id>` and `disable <id>` turn one on and off, and the console's alert list has a switch for each endpoint.

## [0.23.0] - 2026-12-21

Released as `v0.23.0`. The schema changes in place (pre-1.0, one `0001_init.sql`): `provider_credentials.balance`, and `provider_quotas.estimated`, `low_balance` and `plan`. Recreate the database of an instance that ran an earlier version.

### Added

- Subscription usage: the `grok` quota reader, on by default for the `grok-oauth` preset, reads a Grok subscription's credit use in its period, its renewal and tier; the `zhipu` reader reads a GLM Coding Plan's five-hour, weekly and monthly tool allowances (Zhipu and Z.ai); the `kimi` reader reads a Kimi Code plan's windows.
- ChatGPT plan windows from the `x-codex-*` headers of every answer: for Codex clients signed in with ChatGPT, by member and account in each instance, and passed on to the Codex client; for linked ChatGPT plans, as the credential's quota, saved for every instance, so that a spent window rests the credential until it renews. Both alert like a quota read, at most once a minute an account.
- The `newapi` quota reader: a new-api or one-api relay key's limit less its use, as a dollar balance.
- Balances set by hand: a credential's `balance` (`{"amount", "currency", "low"}`, USD or CNY) for vendors whose balance weir cannot read, such as OpenAI and Anthropic API keys; weir subtracts the credential's spending since from the usage log, shows the estimate with source `manual`, and sends `provider.balance_low` under `low`. An estimate never rests a credential. The console sets it from a credential's menu.
- Quota metrics: `weir_quota_window_used_ratio`, `weir_quota_window_resets_in_seconds`, `weir_quota_balance`, `weir_quota_balance_low`, `weir_quota_exhausted`, `weir_quota_read_failing` and `weir_quota_read_age_seconds`, a Quotas and balances row in the Grafana dashboard, and the `WeirQuotaWindowHigh`, `WeirQuotaExhausted`, `WeirBalanceLow` and `WeirQuotaReadFailing` alert rules.
- Quotas show the vendor's `plan`, whether a balance is `estimated`, and its `low_balance`.

### Changed

- `provider.balance_low` says when a balance is an estimate and carries `estimated` in its data.

## [0.22.1] - 2026-12-21

Released as `v0.22.1`. The schema is unchanged.

### Changed

- Alert endpoint and ward webhook secrets must decode to at least 16 bytes (hail v0.9.1): a shorter `whsec_` secret in `alerts.endpoints`, `ward.webhook.secrets` or `ward.webhook.app_secrets` stops weir at startup, `weir admin alerts create` refuses one, and an endpoint already stored with one fails each send until its secret is replaced. Secrets that weir and ward generate are long enough.
- The dove consumer metrics of `oteldove` v0.3.0 carry `messaging.destination.template` instead of `messaging.destination.name`; update dashboards and alert rules that filter on the old attribute.
- Built against the latest Luminyra libraries (cask v0.7.0, codec v0.6.0, conc v0.5.1, conf v0.5.1, disc v0.5.2, dove v0.5.2, dove/nats v0.7.2, hail v0.9.2, ioc v0.4.0, lane v0.7.1, loom v0.6.1, memo v0.9.2, mint v0.2.1, obs/oteltrans v0.5.0, obs/oteldove v0.3.0, obs/telemetry v0.8.1, resil v0.7.1, seal v0.9.1, sl v0.7.1, srv v0.8.2, toll v0.4.4, trans v0.7.1, trans/rpc v0.7.1, ward/sdk v0.8.1, writ v0.5.0, writ/otelwrit v0.3.0).

### Fixed

- A Chat Completions stream passed through to the same dialect no longer leaks the usage-only chunk the client did not ask for when the upstream spaces its JSON differently (loom v0.6.1).
- A gRPC call to weir with more than one `authorization` value is refused as unauthenticated (trans/rpc v0.7.1).
- `lane` reports a path with a backslash as `INVALID_PATH` (lane v0.7.1).
- An API key check whose request ends while the key store is still answering fails as unavailable instead of unauthenticated, and a JWKS that publishes duplicate key IDs ignores only those keys instead of failing as a whole (seal v0.9.1).
- Refused admin commands no longer mark their spans as errors (writ/otelwrit v0.3.0).
- The ward client's machine tokens renew without holding every caller (ward/sdk v0.8.1).


## [0.22.0] - 2026-12-20

Released as `v0.22.0`. The schema is unchanged.

### Added

- `trusted_proxies` (`WEIR_TRUSTED_PROXIES`): CIDR prefixes of the reverse proxies in front of weir. A request from one is attributed to the rightmost `X-Forwarded-For` address outside them, for the console's login limits, the usage log's `client_ip` and the access log.

### Changed

- Billing of audio no longer trusts what the client controls. Raw PCM speech bills at the request's `sample_rate` only when that is below 24 kHz; a higher one bills at 24 kHz, so a huge `sample_rate` cannot shrink the billed seconds to zero. A transcription billed by its uploaded file's duration (the provider reported none, as with `text`, `srt` and `vtt`) bills at least what the file's size plays at the highest bitrate of its kind, 192 kB/s for WAV and FLAC and 512 kbit/s for compressed formats, so a forged WAV byte rate or MP4 duration cannot bill less; real recordings stay under those rates and bill as before. Budget holds use the same duration.
- Console login limits count per client address instead of across all clients: 20 attempts a minute from one address (an IPv6 /64) and 6 for one name from one address. The global cap of 60 a minute, which let anyone lock every admin out by failing to log in, is gone; at most two password checks still run at once. Changing one's own password keeps its limit of 6 tries a minute per member.
- `?key=` authenticates only on Gemini's `/v1beta/` paths; elsewhere a key in the URL is ignored. Use `Authorization`, `x-api-key` or `x-goog-api-key`.
- Route target and credential weights are at most 1000000; larger ones are refused, as their sum could overflow and fail every request of the route.
- `weir` CLI: `-key` and `-token` no longer show `WEIR_KEY` and `WEIR_TOKEN` as their defaults in `-h`; the variables are read after parsing, and a flag wins over either variable. `weir connect claude-code` makes `~/.claude/settings.json`, which then holds the key, readable by its owner only (0600), and syncs it to disk before replacing it.

### Fixed

- A spend cap summed from the usage log no longer forgets spending the log does not hold yet: each bucket keeps what this instance counted when that is more, including what `AddSpend` added while the sum ran and what the usage writer had not written. A burst could otherwise run a credential past its cap.
- A refused ChatGPT or Claude token refresh (400, 401 or 403, or a ChatGPT grant without plan usage) turns the credential off, as a refused Grok refresh does, instead of failing every request with a new refresh.
- OAuth refreshes of one credential run one at a time in each instance; the other requests wait without holding a database connection, then read the stored token, instead of each holding a connection on the row lock, which a shared Grok credential's burst could exhaust the pool with. A refreshed token that cannot be stored is logged at error level, since the upstream may have rotated the refresh token.
- A Grok token the upstream refuses is dropped from the cache when the credential is turned off or a probe is refused, so a credential linked again is not probed with the old token forever. A full token cache drops lapsed tokens before all of them.
- Issuing or updating a key returns the member lookup's real error, such as a database failure, instead of 400 "names no member".
- Testing a proxy with an invalid test page URL fails instead of panicking, and a test page cut short counts as a failure.
- Alerts to configuration endpoints no longer append to the shared list of them, a data race between concurrent alerts.
- Of models.dev IDs differing only in case, the same one wins on every sync, and a provider is not listed twice.
- A committed admin change spreads to the other instances even when the request that made it is cancelled.
- Spend cap sums and quota saves time out after 10 seconds instead of stalling their loop on a hung database.
- Speed measurements not sampled for an hour are forgotten, bounding the memory that direct calls to many model names take.
- Streamed writes reuse one `http.ResponseController` per response.


## [0.21.2] - 2026-12-20

Released as `v0.21.2`. The schema is unchanged.

### Changed

- Requires `github.com/luminyra/writ` v0.3.0. The audit commit layer stays weir's own rather than `writsql.CommitTo` over the store: it spreads a change only when a command raised one, a flag made per call outside the transaction that `writ.After` cannot carry. The admin API and the console are unchanged.

## [0.21.1] - 2026-12-20

Released as `v0.21.1`. The schema is unchanged.

### Changed

- Requires `github.com/luminyra/writ` v0.2.0. The commands log the domain's refusals (not found, conflict, invalid) at info level through `writ.Log` with `writ.RefusedWhen`, instead of a layer that gave those errors an HTTP status, and clear the key cache with `writ.After`. The audit commit layer stays weir's own rather than `writsql.CommitTo`: it runs over a store interface that the use cases' tests fake without a database, and spreads a change only when a command raised one. The admin API and the console are unchanged.

## [0.21.0] - 2026-12-20

Released as `v0.21.0`. The schema is unchanged.

### Changed

- Every admin change is now a writ command, as member and project changes became in v0.20.0: applications, keys (an admin's and a member's own), providers, credentials and linked accounts (ChatGPT and Claude plans, Grok subscriptions), pool proxies, routes, model settings, budgets and alert endpoints. Each is traced (`writ.call.duration`) and logged, refused before any I/O when the caller is not an admin or the input is invalid, and runs in one transaction with its audit entry: a change whose audit entry cannot be written fails instead of committing unaudited. Alerts about what a change turned off or on go out after it committed. Application and key changes still take a new workspace revision in the same transaction. The admin API and the console are unchanged.

## [0.20.0] - 2026-12-20

Released as `v0.20.0`. `0001_init` changed in place: a database made by v0.19 is recreated, not upgraded (see Changed).

### Added

- The **Grok subscription (device authorization)** preset, `grok-oauth`: a SuperGrok or X Premium+ subscription called through the Grok CLI's chat proxy, linked by xAI's OAuth device sign-in from the provider's detail page or `weir admin providers link <provider>`, through the provider's proxy. Its credentials are shared like keys, keep their pacing, and refresh ahead of expiry under a row lock; a refused refresh turns the credential off. `POST /weir/v1/admin/providers/{id}/oauth/start` returns the device link and code for such a provider, and `…/oauth/complete` answers 202 `{"status":"pending"}` until xAI confirms, then creates the credential.
- Pool proxies are checked in the background: one instance, holding a lease, tests every proxy of the pool each `proxy.check_interval` (default 30s, at least 5s; `WEIR_PROXY_CHECK_INTERVAL`) like the console's test button, with a 5 s timeout, four at a time. Two failures in a row mark a proxy down, and every provider that uses it is skipped as `proxy_down` in every instance, without a direct-connection fallback, until one test succeeds. Each change sends `proxy.down` or `proxy.recovered` once, naming the proxy, the error and the affected providers. Proxy JSON shows `state` (`up`, `down`, `unknown`), `down_since` and `failures`; provider JSON shows `proxy_down: true` while its proxy is down. The console's proxies page shows each proxy's state with its last check, a provider's page warns while its proxy is down, the providers and accounts lists show it, and alert endpoints can choose the new events, now listed with names. A provider's own `proxy` URL is not checked. Schema: `proxies` gains `failures` and `down_since`.
- `weir_web_search.require_evidence`: a forced, non-streaming search request fails with 502 `web_search_missing`, in the client API's error shape and with the report, when the answer has no search result with a URL, instead of returning an answer the model may have written from memory. The report then carries `sent_model`, the target model weir sent. Requests without it are unchanged.

### Changed

- **Breaking:** `0001_init` changes in place: `proxies` gains `failures` and `down_since`. A database made by v0.19 fails cask's checksum check: dump its data, create a fresh database with `weir migrate`, and restore the data into it.
- Linked OAuth credentials (`chatgpt-plan`, `claude-oauth`) refresh with up to 30 s instead of 20 s, and when a refresh ahead of expiry fails for a passing reason, such as a timeout, the current access token is used while it has more than 30 s left; a refused refresh still fails.

### Fixed

- Web search citations: a source ID that two results share with different URLs no longer binds a `[N]` marker to either page.

## [0.19.1] - 2026-12-19

Released as `v0.19.1`.

### Fixed

- weir builds again: it requires loom v0.6.0, which has the `Options.Passthrough`, `EncodeRequest` and `Error.Code` that v0.19.0 uses. v0.19.0 required loom v0.5.0 and did not compile, so it has no image.

## [0.19.0] - 2026-12-19

Released as `v0.19.0`. The schema is one migration, `0001_init`: a database made by an earlier version is recreated, not upgraded in place (see Changed).

### Added

- The console has an accounts page: every provider credential and subscription with its use and trend, the tightest allowance window its vendor reports, its spend cap and its state, the ones running out first. The overview charts requests by weekday and hour, the cache hit rate and the cost by provider or model; the usage page the latency distribution and why requests failed. Lists fit phones as cards, and table cells show icons, status dots, meters and trends.
- `POST /v1/decisions` passes OpenAI's Decisions API through, for chat routes, to the targets whose provider has a `decisions` endpoint; the `openai` preset has one, and `endpoints.decisions` sets one on another provider. It routes, fails over, paces, limits concurrency and budgets like the other passthrough APIs and replaces only `model`. The usage log names the API `decisions` and counts `usage.input_tokens` as input, cache reads (`cached_tokens`) and five-minute cache writes (`cache_write_tokens`), priced at the model's rates, with no output tokens. Rewrite rules may name the `decisions` API, and a provider test may pick its `decisions` endpoint. No schema change.
- Credential pacing: `min_interval_ms` on a credential is the least time between the starts of two upstream model calls on it, across instances, kept in PostgreSQL and timed by its clock; `search_min_interval_ms` paces apart the calls weir makes to a vendor's search API for web search. Every model call of a web search loop counts. A first attempt waits for the next start as long as the route's `queue_wait_ms` allows, else the credential is skipped and the client gets 429 (`route_queue_timeout`, or `credential_pace` on a route without a queue) with `Retry-After`. The admin API, `weir admin providers credentials` and the console's credentials table set them.
- Web search errors carry a machine-readable code in each client API's error shape: OpenAI's `error.code`, a `code` beside Anthropic's `error.type`, a `google.rpc.ErrorInfo` reason in Gemini's `error.details`, with `weir_web_search` in the error object holding the code and each refused target's provider, model and reason. The codes are `web_search_unsupported`, `web_search_rejected`, `web_search_off`, `web_search_stateful`, `web_search_no_endpoint` (400) and `web_search_missing` (502).
- The `weir_web_search` report names the `model` that answered, as the vendor's answer names it, or the model weir sent when it names none (DashScope).
- Keys can be disabled and enabled again: `"disabled"` on key create and PATCH, and in key JSON. A disabled key is refused like a revoked one but keeps its settings, its allowed list included.
- The audit entry of a key change records its `member_id`, `project_id` and `disabled`, and for a move the `previous_member_id`, `previous_application_id` or `previous_project_id`.
- The console's theme color can be picked per browser: weir's butter, seven presets (ocean, violet, teal, emerald, orange, pink, graphite) or any color, from the user menu, the search menu or the Appearance card on My account. A custom color derives its hover, wash, text and ring colors, and the ink on it, in both schemes.
- A pool of named upstream proxies (`http`, `https`, `socks5`, `socks5h`), with the username and password apart from the URL and the password sealed like a credential: `/weir/v1/admin/proxies` lists, creates, edits and deletes them, `POST /weir/v1/admin/proxies/{id}/test` sends a request through one and records the latency and the exit IP and country, and `POST /weir/v1/admin/proxies/test` tests one before it is saved. A provider uses one by `proxy_id` instead of its own `proxy` URL, so that changing the proxy changes every provider that uses it; a proxy in use cannot be deleted. The console has a Proxies page and a proxy picker in a provider's settings. The `proxies` table and `providers.proxy_id` are in `0001_init`.proxy_id`.
- Members edit their own profile and password, admin or not: `PATCH /weir/v1/me` changes their `name`, `email` and `avatar` (a PNG, JPEG or WebP `data:` URL of at most 96 KiB), and `PUT /weir/v1/me/password` sets their console password, with the `current` one when they have one. A new password ends the member's other console sessions and starts the asking one again; a profile edit ends none. Members whom ward signs in change only their picture. `GET /weir/v1/me` says whether the member has a console `password`. The console's My account page has a profile card with the picture, which it crops and scales in the browser, and the user menu shows it and links there.
- A provider's `models` lists the models it offers, as the admin chose them; create and PATCH take it, a PATCH replaces it and `[]` clears it. `GET /weir/v1/admin/providers/{id}/models/upstream?credential=` reads the upstream's own models list (OpenAI, Anthropic, with its pages, and Gemini) with the named or first enabled credential through the provider's proxy, without saving it: `{"models": [{"id"}]}`, 400 for Vertex AI and Bedrock, 502 naming the upstream's status when it fails. Routes still take models a provider does not list.
- A credential's `price_rate` multiplies the model's price for the requests it serves: the recorded cost, budget settlement and the budget reservation of an attempt on it use the price times the rate.
- A credential's `spend_cap` (`{"amount", "window"}`, with budget windows: `day`, `week`, `month` in `budgets.time_zone`, or a rolling duration) rests it, as routing event `credential_spend_cap`, once its cost in the usage log for its provider and label reaches the amount in the current window, until the window renews. Each instance sums it every 30 seconds and counts its own requests at once. Credential JSON shows `spent` and `capped_until`, and `credential.spend_capped` alerts once per renewal. Credential create and PATCH, and provider create with `credentials`, take both; `null` removes the cap and `""` resets the rate.
- A preset's `passthrough` lists the vendor's own request members that a request translated to another API keeps: `thinking` for `volcengine` and `zhipu`, `enable_thinking` and `thinking_budget` for `bailian`. A Chat Completions request with `thinking` to Doubao keeps it on Ark's Responses API.

### Changed

- The schema is one migration again, `0001_init`, with the tables and columns of the earlier `0002`–`0003` and of this release folded in. A database made by an earlier version cannot be upgraded in place: dump its data, create a fresh database with this version's `weir migrate`, and restore the data into it.
- A route's `queue_wait_ms` may be up to 600,000 (ten minutes), so that requests can wait for a credential paced at a few requests a minute.
- Member and project changes are writ commands, and their audit entry is written in the change's transaction: when it cannot be written, the change fails instead of committing unaudited. The commands are traced (`writ.call.duration`) and logged. Requires `github.com/luminyra/writ` and `writ/otelwrit` v0.1.0.
- A key create or PATCH naming an unknown application answers 400 `application: names no application`, not 404. A key write naming an unknown member, application or project names which one.
- A caller can no longer move their own current key to another member, nor disable it.
- Requires loom with `Options.Passthrough`, `EncodeRequest` and `Error.Code` (unreleased; built through the Luminyra workspace until loom is released).

### Fixed

- The `weir_web_search` report lists as sources the URLs an answer cites that no search listed, after the listed ones. Ark's `web_search_call` carries only the query, and the pages it found are only in `url_citation` annotations, so a Doubao answer with citations had no sources.

- Renaming a provider (PATCH `name`) moves the route targets that name it, in the same change; before, routes kept the old name and stopped resolving. The audit entry records `previous_name`.
- A provider test goes through the proxy the provider has in the database, so a test right after changing the proxy uses the new one.
- A credential's concurrency lease survives a failed heartbeat: a refresh error is retried, and a request is cut off only when the lease row is gone or its lease could expire. A lease lost while waiting for a paced credential's next start now skips that credential for another target (`credential_concurrency_unavailable`) instead of failing with 502; one lost mid-stream records `credential_lease_lost`, keeps the budget hold pending and no longer counts against the provider's health.

## [0.18.0] - 2026-12-19

Released as `v0.18.0`.

### Added

- Web search: a client asks to search the web with its API's own tool (Responses `web_search`, Chat Completions `web_search_options`, Anthropic's `web_search` server tool, Gemini's `google_search`) or with the extension member `weir_web_search` (`force`, `max_searches`, `max_results`, `strategy`, `freshness`, location, domains, `context_size`, `raw`), and weir sends each vendor's native search: the Responses tool to OpenAI, Azure OpenAI, Volcengine Ark and xAI, Anthropic's server tool, DashScope's native API with `enable_search` for Qwen, TokenHub's `web_search_options`, Zhipu's and Spark's `web_search` tool, Qianfan's AI search, Kimi's builtin `$web_search`, whose calls weir echoes back until Kimi answers, and DeepSeek's search API, which weir calls for the searches the model asks for. Citations come back in the client's API (`url_citation` annotations, `web_search_call` items, `web_search_tool_result` blocks and `web_search_result_location` citations), streamed included, and with `weir_web_search` or `X-Weir-Web-Search-Raw` as the `weir_web_search` report of sources, citations with their spans in code points, and the vendor's raw payloads. See the README's Web search section.
- A provider's `web_search` (`{"mode": "native" | "off" | "reject", "adapter", "options"}`) and a route's `web_search` choose how requests that ask to search are served; a request with `weir_web_search` goes only to providers that search natively, and is refused with 400 naming why when none can. The console shows each provider's search mechanism.
- The `tokenhub` (Tencent TokenHub, Hunyuan), `qianfan` (Baidu Qianfan, ERNIE) and `spark` (iFlytek Spark) presets, and native search adapters on the `openai`, `azure-openai`, `anthropic`, `claude-oauth`, `vertex`, `volcengine`, `xai`, `bailian`, `zhipu`, `moonshot` and `deepseek` presets.
- The usage log and `/admin/usage` count each request's web searches in `web_search_calls`, priced at the model's `web_search_calls` rate; budgets reserve the searches a request may run. Migration `0003_web_search` adds the column and the provider and route settings.

### Changed

- The web console takes a TailAdmin-like look: a neutral gray page, white cards with a hairline border, and a pale butter yellow as weir's brand color, filled under dark ink, with a deep amber for text. The user menu and a light/dark toggle sit in the top bar; switching between light and dark grows the new scheme from the toggle as a view transition, at once for reduced motion. Overview and usage figures carry icons, and sections can render as cards.

## [0.17.0] - 2026-12-18

Released as `v0.17.0`.

### Changed

- On startup, srv v0.8.1 validates `[lifecycle]` (`LIFECYCLE_*`): when `drain_delay` plus `withdraw_timeout` is not less than `shutdown_timeout` (30s by default), weir exits with a usage error instead of starting with a shutdown that cannot fit its budget. With `[discovery]` announcing and no `withdraw_timeout`, the announce timeout, or 5s, counts as `withdraw_timeout`.
- `weir version`, and the version weir reports, come from `srv.Version`: a binary built without a module version reports its VCS revision, with `+dirty` for a modified working tree, instead of `devel`.
- A panic in a lifecycle component, a dependency check or an ioc service is logged as `conc: task panicked: <value>` with its stack instead of `panic: <value>` (srv v0.8.1, ioc v0.3.1, conc v0.5.0).
- Built against the latest Luminyra libraries: lane v0.7.0 and hail v0.8.0 read `Retry-After` with resil v0.7.0, so a signed value such as `+5` is ignored and hail marks an alert webhook answered with a valid `0` or past date as throttled; disc v0.5.1 and disc/consul v0.5.1 release their retry timers as soon as they stop; memo v0.9.1 reports a panicking adapter as `conc: task panicked`. Requires srv v0.8.1, ioc v0.3.1, cask v0.6.0, conc v0.5.0, hail v0.8.0, lane v0.7.0, memo v0.9.1, resil v0.7.0, obs/telemetry v0.8.0, obs/otelresil v0.3.0, obs/oteltrans v0.3.1, trans/rpc v0.7.0 and trans/sse v0.3.1; trans stays at v0.6.0 (with trans/rest v0.5.0 and trans/proto v0.3.3) until hail and obs/oteltrans are released for trans v0.7.0.

## [0.16.0] - 2026-12-18

Released as `v0.16.0`.

### Added

- The web console signs in with a local member's name and password, besides a weir key or a ward access token. `POST /weir/v1/auth/login` sets a secure HttpOnly cookie holding a random session identifier; a session lasts up to 12 hours, or 30 days with Remember. `POST /weir/v1/auth/logout` revokes it, and resetting a member's password or editing the member invalidates their earlier sessions. Admins set or reset a password with `PUT /weir/v1/admin/members/{id}/password` or **Members → … → Set password**; passwords are hashed with Argon2id. Password sign-in needs the console and the API on the same HTTPS origin.
- The **Claude OAuth (linked billing)** preset links a Claude organization through Claude Platform OAuth for organization API billing. Configure `claude_client_id` and `claude_client_secret` (`WEIR_GATEWAY_CLAUDE_CLIENT_ID`, `WEIR_GATEWAY_CLAUDE_CLIENT_SECRET`), choose **Link Claude organization** on the provider and approve as a Claude organization admin or billing user. Members call the linked organization through `GET /v1/claude/models` and `POST /v1/claude/messages`; weir seals and rotates the tokens.

### Changed

- Migration `0002_console` adds the `console_passwords` and `console_sessions` tables; it runs on startup.
- Built against the latest Luminyra libraries: lane v0.6.1 strips spoofable forwarding headers from untrusted clients, toll v0.4.1 matches pricing windows on the wall clock and rejects negative factors, and memo v0.8.0 logs a Loader panic no caller waits for instead of crashing.

## [0.15.1] - 2026-12-17

Released as `v0.15.1`.

### Fixed

- On phones the overview's flow table cut off its failed column, and the members and keys tables pushed their state and actions off screen. The flow table stacks each band's ends in one column, members' actions sit in a menu, and narrow screens move a member's email and a key's member and application under the name.

## [0.15.0] - 2026-12-17

Released as `v0.15.0`.

### Changed

- The web console has its own look, taken from weir's cover: river teal, slate and paper white, with maple red kept for failures and things that are off. Text is set in IBM Plex Sans (bundled, so the console loads no fonts from elsewhere) with large tabular figures for totals, and monospace is kept for identifiers you copy. The chart palette is checked for color-vision deficiency and contrast in both schemes, and every chart with more than one series has a legend.
- The overview opens with what needs attention, four totals and a flow of the range's requests from applications through routes to the providers that served them, each band as wide as its traffic and failing or unserved bands in red; below 640 pixels, or on request, the flow is a table. Failed requests are charted on their own scale beneath the successful ones, the 95th percentile duration has its own chart so it no longer flattens the medians, and cost per day marks today and unusual days.
- A top bar holds breadcrumbs, the 7, 30 or 90 day range of the overview, usage and account pages (kept in the URL), and a search that jumps to any page, provider or route and switches scheme or language (Ctrl K or ⌘K).
- Provider and route pages put their settings on the left and their live status, 14 days of traffic, quotas and provider models on the right. Lists of providers and routes show each one's last 14 days of requests and failures, credentials have their actions in one menu, and tables are denser, with fewer badges.
- The sign-in page and the search menu load only when needed, so the first load is 896 kB of JavaScript (295 kB compressed), down from 933 kB.

## [0.14.1] - 2026-12-17

Released as `v0.14.1`.

### Fixed

- The web console builds on case-sensitive file systems again: v0.14.0 recorded `src/app.tsx` as `src/App.tsx`, so its type check and image build failed on Linux.

## [0.14.0] - 2026-12-17

Released as `v0.14.0`.

### Changed

- The web console is rebuilt on open-source parts in place of its hand-written ones: shadcn/ui components on Base UI in a shadcn-admin layout, TanStack Router with a chunk per page, TanStack Query, TanStack Table data tables, react-hook-form with zod for every form, i18next with English and Chinese catalogs, shadcn charts over Recharts, sonner toasts and React DayPicker. Every page and action is kept. Its first load is smaller (933 kB of JavaScript, 307 kB compressed, from 1,293 kB and 398 kB), charts load only on the pages that draw them, and it still runs under a CSP without `'unsafe-inline'` or `'unsafe-eval'`.
- Usage, account and keys filters live in the console's URL, so a filtered page can be bookmarked or shared.

## [0.13.0] - 2026-12-17

Released as `v0.13.0`.

### Added

- The Codex preset accepts requests from a ChatGPT-signed-in Codex client at `/v1/codex`. The gateway checks the Weir key separately and forwards the caller's ChatGPT credential only to the official Codex backend.
- Personal self-hosted installations can enable browser authorization and callback paste for ChatGPT Plan. Linked accounts use the official Responses API and are scoped to the member who authorized the account.

### Changed

- A provider's own built-in models are priced before the synced LiteLLM list; the built-ins of other presets still come after it.
- Built-in prices checked against every vendor's pricing page on 2026-12-17. DeepSeek is billed at its off-peak price, the one most hours pay. Kimi gains one-hour cache writes and Kimi, Qwen, Mistral and Voyage batch prices; xAI, MiniMax and the OpenRouter models gain web search; Doubao gains audio input; Claude on OpenRouter gains one-hour cache writes. Pricing pages that moved are updated.
- Volcengine's DeepSeek V4.1 Flash is `deepseek-v4-1-flash-261214`.

### Fixed

- qwen3.7-plus was priced at 1.5 and 5.9 yuan per million tokens (4.4 and 17.7 above 256K); Bailian lists 2 and 8 (6 and 24), with cache hits at 0.4 (1.2) and cache writes at 2.5 (7.5).
- DeepSeek V4.1 Flash on OpenRouter was priced like DeepSeek's own API; OpenRouter charges 0.034 in, 0.46 out and 0.009 for cache hits.
- Groq's gpt-oss-20b cache hits cost 0.085, half its input price, not 0.09.

## [0.12.0] - 2026-12-16

Released as `v0.12.0`.

### Added

- Built-in models for every provider preset and cloud platform: context windows, output limits, modalities and prices, with cache, long-context and service-tier rates, each with the vendor's pricing page and the day it was checked (2026-12-16). They price models after the synced LiteLLM list and before `pricing.litellm_file`, so an offline gateway prices them too. `make catalog` regenerates the list from LiteLLM and models.dev.
- `pricing.cny_per_usd`, default `6.68`: the yuan per dollar that converts the built-in prices of Moonshot, Zhipu, Bailian, Volcengine, MiniMax and SiliconFlow, which stay in yuan in the list.
- `GET /weir/v1/admin/presets/models` and `weir admin presets models`: the built-in models with the price weir charges and where it comes from; `POST /weir/v1/admin/presets/routes` and `weir admin presets routes`: a route for each chosen model of a provider in one step.
- `split` on `GET /weir/v1/admin/usage`, which divides each row by a second dimension, and the median time to first token and median and 95th percentile duration of each row.
- Console charts, with Recharts and a palette checked for color-vision deficiency in light and dark: requests, errors and cost per day, cost by model, latency and the busiest routes on the overview; usage per day by any dimension and tokens per day; routing reasons on Capacity; budget stats.
- The console's Models & prices page lists the built-in models by provider with search, price source and one-click routes or overrides; the route form suggests known models with their price and context window.
- The console uses weir's logo and cover art, as its icon, in the sidebar and on the sign-in page, and shows times relative with the exact time on hover.

### Fixed

- The console's route form said a lower `priority` goes first; the higher one does.
- The console image installs with `pnpm-workspace.yaml`, whose release-age exception it ignored.

## [0.11.0] - 2026-12-16

Released as `v0.11.0`.

### Added

- `max_concurrency` on provider credentials, in the admin API, the CLI and the console: slots in PostgreSQL, shared by every instance and held to the end of a stream, cap a credential's requests in flight. Routing skips a full credential and answers 429 with `Retry-After` when every one is full.
- `max_concurrency` on applications, members and keys: a request needs a free slot at each scope that has one, taken in one transaction; recent requests name the scope that refused it.
- `allowed_providers` on applications: the providers, by ID, that their keys may reach, `["*"]` for all, the default. Model discovery, inference, token counting and failover keep to them.
- The `least_loaded` strategy, which ranks targets and credentials by their share of slots in use, then by recent time to first byte; and `queue_limit` and `queue_wait_ms` on routes, which let requests wait briefly, in order, for a slot.
- Routing events in each usage record: up to 12 targets skipped, refused for capacity or retried on the way, with `GET /weir/v1/admin/routing/recent` and `GET /weir/v1/admin/capacity`, and the console's Capacity & routing page.

- A reworked console: accessible selects, searchable pickers, checkboxes, switches, number fields, date pickers, dialogs, tooltips and menus from Base UI; icons; toasts; skeletons while loading; a user menu for language and appearance; and short animations with Motion that respect reduced motion.

### Fixed

- The console treated an HTML answer for `config.json`, as hosts that send `index.html` for every path give, as a broken config; it now calls its own origin.

### Changed

- **Breaking:** `0001_init` gains the slot tables and the new columns: drop and recreate the database.

## [0.10.0] - 2026-12-16

Released as `v0.10.0`.

### Added

- `admin.cors_origins`: origins of web pages, such as the console's, that may call the admin API, with the token in `Authorization` and no cookies.
- The web console in `web/` is a static site deployed on its own, on any static host or in the nginx image of `web/Dockerfile`. `config.json` beside its `index.html` names the weir it calls; without it the console calls its own origin. `make web` and `make web-check` build and check it.

### Removed

- **Breaking:** personal mode: `weir personal`, `weir auth`, the `/personal/*` control API, OpenCode provider plugins and the subscription account pools. weir is a team gateway over API keys and enterprise endpoints.
- **Breaking:** the console embedded at `/console/`, and `console.disabled`; weir serves no pages.

### Changed

- **Breaking:** `0001_init` loses the `personal_settings`, `subscription_accounts`, `account_pools` and `pool_members` tables and `workspace.kind`: drop and recreate the database.

## [0.9.0] - 2026-12-16

Released as `v0.9.0`.

### Added

- `[identity]`: the listener serves mutual TLS with weir's seal/workload identity and learns the calling service, and weir calls ward and reads its keys with it, adding a service token when it has a secret.

### Changed

- The console's source moved from `web/` to `internal/port/console/web`, beside the build it produces and the Go package that embeds it.

## [0.8.0] - 2026-12-16

Released as `v0.8.0`.

### Added

- A web console at `/console/`, embedded in the binary. With an admin key it covers the whole gateway: overview, usage and recent requests, providers and credential pools, quotas and test requests, routes and their live status, model prices, members, keys, applications, projects, budgets, alert endpoints and the audit log. Other keys see their own keys, budgets and usage. `console.disabled` turns it off.
- `weir personal` serves the console too and prints a link carrying the control key in the URL fragment. It mounts and unmounts accounts, reads allowances and edits the model aliases.
- `GET` and `POST /personal/quotas`: the quotas of `/v1/quotas` through the control API, with the control key.
- `make console` and `make console-check`, and a CI job that lints and tests the console and checks its committed build.

### Changed

- Internal: personal mode is composed like the team server, in `internal/weir`, and the store is split by aggregate. Commands, flags, APIs, configuration and schema are unchanged.

### Fixed

- In personal mode, the quota reading of an account mounted at runtime, or of an account under a new alias, takes part in routing at once rather than from the next refresh.

## [0.7.0] - 2026-12-16

Released as `v0.7.0`.

### Added

- `[discovery]` registers weir's listen address in Consul while it is ready and withdraws it before draining, and lets `ward.address` be `disc:///ward`.

### Changed

- Calls to ward go through `obs/oteltrans.Client`: they carry the trace, have a deadline, retry idempotent methods and open a breaker while ward keeps failing.
- A plain `http` `ward.issuer` or `ward.jwks_url` may name a subdomain of `localhost`, such as `auth.localhost`, which stays on loopback.
- Requires ward sdk v0.7.0, disc consul/v0.5.0 and obs oteltrans/v0.2.0.

## [0.6.0] - 2026-12-16

Released as `v0.6.0`.

- **Breaking:** the configuration is TOML. `-config` names a `.toml` file, the image reads `/etc/weir/weir.toml`, and durations and prices are strings, such as `cache_ttl = "5m"` and `rates = { input_tokens = "3" }`; a bare number is refused for a price. The example is `examples/weir.toml`, and quay's configuration for `weir personal` is `examples/personal/quay.toml`.
- The built-in provider presets are embedded as `presets.toml`. The Prometheus rules stay YAML, Prometheus's format.
- Require cask v0.5.0, codec v0.5.0, conf v0.5.0, dove nats/v0.7.0, lane v0.6.0, obs/telemetry v0.7.0, seal v0.7.0, sl v0.7.0, srv v0.7.0 and ward sdk/v0.6.0, whose configuration types carry TOML keys.

## [0.5.0] - 2026-12-15

Released as `v0.5.0`.

- The API key cache is measured with obs/otelmemo (`api_keys`), shared rate limiters and upstream outlier ejections with obs/otelresil, catalog fetch retries count in `resil.retries` (`catalog`), and ward's NATS events are traced with obs/oteldove.
- Alert deliveries are traced and measured with obs/otelhail: each attempt is a `deliver <type>` client span in the trace that raised the alert, replacing the `alert.deliver` root span, with `hail.events`, `hail.attempt.duration` and `hail.event.age`.
- NATS is opened with dove/nats `Connect`; requires ward sdk v0.5.0, lane v0.5.0, seal v0.6.0, memo v0.7.0 and tick v0.3.0.

## [0.4.0] - 2026-12-15

Released as `v0.4.0`.

### Changed

- **Breaking:** the migrations are squashed into one, `0001_init`, which creates the current schema. Until 1.0 it changes in place instead of gaining new migrations. A database made by an earlier version fails cask's checksum check: drop and recreate it.

## [0.3.0] - 2026-12-15

Released as `v0.3.0`.

### Added

- Speech APIs: `POST /v1/audio/transcriptions` and `/v1/audio/translations` for `transcription` routes, `POST /v1/audio/speech` for `speech` routes, passed through to providers' OpenAI endpoints (Azure OpenAI's v1 and deployment URLs included) with routing, failover before the first byte, cooldowns, sticky sessions, rewrite rules, key limits and budgets as for chat. Uploads are multipart forms of one file, spooled past 1 MiB to a temporary file so that failover resends them without holding them in memory; every response format and streamed transcript events pass through, and speech audio streams back as it comes.
- Speech metering: tokens when the provider reports them (`audio_input_tokens`, `audio_output_tokens`), else the seconds of audio from the answer or measured from the file's container (WAV, MP3, ADTS AAC, MP4/M4A including fragmented, FLAC, Ogg, WebM) and the characters spoken, priced with toll's `audio_seconds`, `input_characters` and `seconds` meters. Budgets reserve an estimate from the file's duration or the text's length.
- The usage log, `/admin/usage` and `/me/usage` summaries, `weir usage`, attempt spans and `weir_tokens_total` carry audio tokens, seconds and characters. Probes test speech targets with half a second of silence or a one-word sentence.

### Changed

- The schema gains four `usage_logs` columns and the route kinds `transcription` and `speech` (migration 0020).
- Requires toll v0.4.0.

## [0.2.0] - 2026-12-15

Released as `v0.2.0`.

### Added

- Rewrite rules on routes and providers (`rewrite`): matched by upstream model and API, they `remove`, `default`, `set` or `cap` members of the upstream body by dotted paths, and set or remove headers. The rules of the route asked for apply first, then those of nested routes, then the provider's. `model`, `stream`, `stream_options` and credential headers cannot be changed. Attempt spans carry `weir.rewrite.rules`.
- Automatic prompt cache breakpoints (`gateway.auto_cache`, on by default): an Anthropic request without any `cache_control`, Claude on Vertex AI and Bedrock included, gets breakpoints on the last tool, the end of the system prompt, the last message and the latest user message before it. A rule's `auto_cache` turns it off or on per route, provider or model. Attempt spans carry `weir.cache.auto_breakpoints`.
- Tokens per minute per key (`tpm`, `gateway.default_tpm`): uncached input, cache writes and output, counted when a request ends in a sliding minute shared through PostgreSQL. A key over its limit gets a 429 with `Retry-After`, recorded as `key_token_limit`. Self-service keys may not exceed the default.

### Changed

- The schema gains `routes.rewrite`, `providers.rewrite` and `keys.tpm` (migration 0019).
- With `gateway.auto_cache` on by default, Anthropic requests that marked no breakpoints now write prompt caches; set it to `false` to send them as before.

## [0.1.0] - 2026-12-15

Released as `v0.1.0`.

- Classify provider stream errors and separate clean truncation from upstream disconnects. Preserve credential updates on queue saturation. The default three-minute upstream idle limit includes non-streaming calls.

- Track RPM by key ID and reclaim idle buckets after five minutes. At 100,000 keys the oldest bucket is replaced. Shared counters use weir_rpm and start a new window on upgrade.

- Limit self-service keys, token counts, responses and stream stalls. Sanitize upstream errors for members, reject truncated streams, back off usage retries, coalesce Vertex refreshes and bound background work and caches.

- Use bounded route labels for model requests while retaining the requested model in usage history.

- Mask query API keys in the public HTTP access log, including administration requests.

### Changed

- **Breaking:** the top-level `ward_issuer` and `ward_apps` settings are removed. An application's ward link is checked with ward itself over its gRPC API, with `ward.address` and the app's key in `ward.secret_keys`; without them links are refused. Existing links stay.
- **Breaking:** with `ward.issuer` set, members are not created by hand or bootstrapped, and keys go only to the members of ward users.
- The team server is assembled in an ioc container and run by srv (srv v0.5.0): the internal listener answers `/livez` while the database is migrated in a startup hook. The application services moved out of the admin API into one package per capability, and the domain into one package per aggregate.

- Routing moved out of the gateway port into the `inference` application package: the served snapshot, candidates, strategies, stickiness, cooldowns, context windows, cost, and the quota view and poller. The gateway reaches providers, prices, the catalog and quota sources through interfaces that the composition root fills with the adapters, and a test keeps ports, the application and the domain from importing adapters. Behavior is unchanged.
- Upstream attempts run on lane's `Forwarder` (lane v0.3.0). A 2xx response that breaks off, or cannot be translated, before its first byte reaches the client now fails over to the next target instead of ending the request; a stream that breaks before its first event no longer answers 200 with an empty body. A target whose request cannot be built, such as a Vertex AI key Google refuses, is skipped without counting an attempt.
- Provider credentials are sealed by seal/safe (seal v0.4.0). Values stay `wenc1:<key ID>:...` and existing databases open unchanged.
- Chat alerts are rendered by hail/bot (hail v0.5.0): Feishu interactive cards with a header colored by severity, WeCom and DingTalk markdown, and Slack Block Kit with a plain text fallback, each titled `[weir]` and the alert's kind, instead of plain text messages. Standard Webhooks payloads are unchanged. The admin API shows an endpoint URL that does not parse as `(invalid URL)`.

- Personal mode now requires a dedicated PostgreSQL schema. Use `weir personal -preview -import-pool FILE` before migrating old selections. Multiple mounted profiles require an explicit account or pool choice on each model call.
- An explicit empty key allowlist denies all models. Existing unrestricted keys keep their permissions. New keys inherit when the field is omitted.

### Added

- Two servers verify committed revocations with per-request PostgreSQL admission. NOTIFY only refreshes local key caches, including after a failed configuration reload.

- ward as the identity source (`ward.*` settings): the admin API and the CLI take ward access tokens (`-token`, `WEIR_TOKEN`), ward roles make admins, members are created on a user's first call, and ward's user events, by webhook or NATS JetStream, disable the members of users ward disables or deletes and revoke their keys.
- `ward.jwks_url` reads ward's keys from another address than `<issuer>/.well-known/jwks.json`, such as ward inside the cluster (ward/sdk v0.4.2); a plain `http` URL off loopback needs `ward.jwks.allow_http`.
- `weir me` and `POST`/`DELETE /weir/v1/me/keys`: members signed in with ward make and revoke their own keys; a project's `ward_organization_id` takes the keys made for that ward organization.

- Application grants, optional operator-verified Ward links, application-scoped keys, usage and team spending limits.
- Live personal model updates with `weir auth models` and persistent quota readings.

- Local health probes and bounded subscription quota refreshes in personal mode.
- A [Quay example for local model calls](examples/personal/quay.yaml).
- `weir auth add`, `remove` and `mounted` to manage personal accounts at runtime, with PostgreSQL selections independent of the listener port and uninterrupted requests in flight.
- `weir personal` and `weir auth` for local Codex and Claude Code subscriptions and OpenCode 1.x provider plugins.
- Personal subscription pools with isolated profiles, quota routing, `weir auth usage` and authenticated `GET` and `POST /v1/quotas`.
- A model gateway serving the OpenAI Chat Completions, OpenAI Responses, Anthropic Messages and Gemini APIs, with token counting and model lists, keys in any of the four APIs' headers, and errors in the client's API.
- Providers from embedded presets or custom OpenAI- and Anthropic-compatible endpoints, with credentials sealed by AES-256-GCM under a key ID and resealed after a key rotation.
- Routes with priority and weighted strategies, sticky sessions, failover before the first byte, cooldowns from rate limit headers, outlier ejection, a retry budget, per-key request rates, and providers turned off when they refuse their credential.
- Translation between the four APIs through loom, behind one internal package.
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
- Cache-aware stickiness: a route's `stickiness` is `auto`, `session` or `off`. `auto`, now the default of sticky routes, keeps a session on the target and credential that last served it while the prompt cache is plausibly warm, `gateway.cache_ttl` (5m) after each request or an hour after a request with a 1h `cache_control` breakpoint, and lets the strategy choose again once it lapses. Sessions are remembered in memory up to `gateway.max_sessions`, and shared through PostgreSQL (`session_affinity`) with `gateway.share_sessions`. `session` is the earlier rendezvous hashing.
- Tracing end to end: the public listener continues the client's `traceparent`; each request gets a `gateway` span and each upstream attempt a GenAI client span (`gen_ai.*` and `weir.*` attributes: provider, credential label, attempt, outcome, cooldowns, token usage, time to the first chunk) parent of the request to the provider, which receives the trace. Server spans and `http_server_*` metrics are named by route. Catalog syncs, quota reads, probes, reloads, maintenance, usage writes and alert deliveries run in traces of their own, and catalog fetches and webhooks get client spans and `http_client_*` metrics. Every log record of a request or background run carries `trace_id` and `span_id`.
- Usage records keep the request's trace ID (`trace_id`, a new column): `GET /weir/v1/admin/usage/recent?trace_id=` and `weir admin usage recent -trace` find a request from a trace or a log line.

### Changed

- Sticky routes default to `auto` stickiness: a migration sets `stickiness` to `auto` for sticky routes and `off` for the others. Set `stickiness` to `session` to keep the rendezvous hashing of earlier versions.
- Token estimates, for budgets, context windows and counting without an upstream, count each image or other base64 blob as 1,600 tokens instead of a quarter of its size.
- Only one instance probes at a time, holding a lease in PostgreSQL (`leases`) for three probe intervals; another takes over when it stops or its lease expires.
- weir's metrics declare annotation units such as `{request}`, `{token}/s` and `{probe}`, as the OpenTelemetry conventions ask; the Prometheus names stay the same.
- The cost metric is exported as `weir_cost_usd_total`, no longer `weir_cost_USD_total`; the dashboard and the `WeirSpendHigh` rule follow. Update your own queries.

- A provider's credential moved into its pool (`provider_credentials`); the migration keeps existing providers working with a `default` credential, and a provider turned off for a refused credential becomes one whose credential is off. `provider.disabled` now concerns providers an admin turns off and providers without credentials.

### Removed

- `gateway.sticky_ttl`: `session` stickiness keeps no state, and `auto` stickiness follows the prompt cache with `gateway.cache_ttl`.
