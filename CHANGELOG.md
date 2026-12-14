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
