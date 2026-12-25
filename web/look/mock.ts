import type { ServerResponse } from "node:http";

import type { Connect, Plugin } from "vite";

import type { Alert, Application, AuditEntry, Budget, CredentialCapacity, Key, KeyOptions, MCPCall, MCPServer, Me, Member, Model, Preset, PresetModel, Project, Provider, Proxy, Quota, Route, RoutingEvent, SafetyPolicy, Status, Summary, TargetStatus, UsageRecord, UsageRow } from "../src/lib/api.ts";

// mock answers as weir's admin API does, with made-up data, for looking at
// the console without a weir or a ward. Changes are accepted and forgotten.
// The cookie "look" shows the console's other states: empty, error, slow, or
// partial, where the allowances never come and the routes per day cannot be
// read; member, who sees their own account alone, as viewer does, which is what
// bridge calls it; and denied.

const at = (days: number, hours = 0) => new Date(Date.now() - (days * 24 + hours) * 3_600_000).toISOString();
const date = (days: number) => at(days).slice(0, 10);

const members: Member[] = [
  { id: "m-lin", name: "林夏", role: "admin", disabled: false, email: "linxia@example.com", created_at: at(200) },
  { id: "m-tomas", name: "Tomás Ortega", role: "member", disabled: false, email: "tomas@example.com", max_concurrency: 4, created_at: at(120) },
  { id: "m-ines", name: "Inês Carvalho", role: "member", disabled: true, ward_user_id: "u-ines", ward_deleted: true, email: "ines@example.com", created_at: at(90) },
  { id: "m-aki", name: "秋山 結衣", role: "member", disabled: false, created_at: at(40) },
];
// ward's word on its apps: the first has an icon, and that of the second
// cannot be had.
const shop = "01a2a202-8d43-7a49-bd6d-8588e016ad4d";
const notes = "01a2a202-8d51-76f5-a2d8-edf9261bb394";
const wardApps = (url: URL) => ({ apps: [{ app_id: shop, name: "山隅书店" }, { app_id: notes, name: "Fieldnotes" }].filter((a) => url.searchParams.getAll("app_id").includes(a.app_id)).map((a) => ({ ...a, icon_url: `${url.origin}/oauth2/apps/${a.app_id}/icon/look/128.png` })) });
const wardIcon = '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" fill="#0f766e"/><path d="M12 20l18 5v24l-18-5zM52 20l-18 5v24l18-5z" fill="#fff"/></svg>';

const apps: Application[] = [
  { id: "00000000-0000-0000-0000-000000000001", name: "default", disabled: false, allowed: ["*"], allowed_providers: ["*"], created_at: at(200) },
  { id: "app-reader", name: "Reading room", disabled: false, allowed: ["sonnet", "gpt-mini"], allowed_providers: ["p-anthropic", "p-openai"], max_concurrency: 20, safety_policy: "pol-1", durable_usage: true, ward_app_id: shop, created_at: at(150) },
  { id: "app-search", name: "catalogue-search", disabled: false, allowed: ["embeddings", "rerank"], allowed_providers: ["*"], ward_app_id: notes, created_at: at(80) },
  { id: "app-night", name: "night-batch-translation", disabled: true, allowed: ["*"], allowed_providers: ["*"], created_at: at(30) },
];
const projects: Project[] = [
  { id: "prj-catalogue", name: "Winter catalogue", description: "Copy and translations of the 2026 catalogue", created_at: at(60) },
  { id: "prj-lakeside", name: "Lakeside Research Library", ward_organization_id: "org-lakeside", created_at: at(33) },
];
const keys: Key[] = [
  { id: "k-01kd4x7m", name: "bootstrap", member_id: "m-lin", application_id: apps[0].id, admin: true, rpm: 0, tpm: 0, last_used_at: at(0, 1), created_at: at(200) },
  { id: "k-01kd4x8n", name: "Claude Code, Tomás", member_id: "m-tomas", application_id: apps[1].id, project_id: "prj-catalogue", admin: false, allowed: ["sonnet"], rpm: 60, tpm: 200_000, expires_at: at(-20), last_used_at: at(0, 3), created_at: at(90) },
  { id: "k-01kd4x9p", name: "search service", member_id: "m-aki", application_id: apps[2].id, admin: false, rpm: 600, tpm: 0, disabled: true, last_used_at: at(9), created_at: at(70) },
  { id: "k-01kd4xaq", name: "", member_id: "m-ines", application_id: apps[0].id, admin: false, rpm: 0, tpm: 0, revoked_at: at(12), created_at: at(88) },
];
const providers: Provider[] = [
  { id: "p-anthropic", name: "anthropic", preset: "anthropic", resolved_endpoints: { messages: "https://api.anthropic.example/v1" }, credentials: [{ id: "c-a1", label: "main", weight: 3, max_concurrency: 16, spend_cap: { amount: "200", window: "month" }, spent: "148.20" }, { id: "c-a2", label: "spare", disabled: true, disabled_by: "auto", disabled_reason: "401 invalid x-api-key: the credential was refused three times in a row" }], proxy_id: "px-1", models: ["claude-sonnet-5-6", "claude-haiku-5-5"] },
  { id: "p-openai", name: "openai", preset: "openai", resolved_endpoints: { responses: "https://api.openai.example/v1", chat: "https://api.openai.example/v1" }, credentials: [{ id: "c-o1", label: "team", balance: { amount: "50", currency: "USD", low: "10", since: at(10) } }], models: ["gpt-5.4-mini", "text-embedding-3-large"] },
  { id: "p-zhipu", name: "zhipu", preset: "zhipu", resolved_endpoints: { chat: "https://open.bigmodel.example/api/paas/v4" }, credentials: [{ id: "c-z1", label: "coding-plan" }], models: ["glm-5"] },
  { id: "p-local", name: "llama-in-the-cellar", resolved_endpoints: { chat: "http://10.0.4.12:8000/v1" }, credentials: [{ id: "c-l1", label: "none" }], disabled: true, disabled_by: "admin", disabled_reason: "周五前搬到新机柜" },
  { id: "p-bedrock", name: "bedrock-eu", preset: "bedrock", resolved_endpoints: { messages: "https://bedrock.eu.example/v1" }, credentials: [{ id: "c-b1", label: "eu-central-1", weight: 1 }, { id: "c-b2", label: "eu-west-3", weight: 1 }], models: ["anthropic.claude-sonnet-5-6", "anthropic.claude-opus-5-6"] },
  { id: "p-deepseek", name: "deepseek", preset: "deepseek", resolved_endpoints: { chat: "https://api.deepseek.example/v1" }, credentials: [{ id: "c-d1", label: "team" }], models: ["deepseek-v4", "deepseek-r3"] },
  { id: "p-moonshot", name: "moonshot", preset: "moonshot", resolved_endpoints: { chat: "https://api.moonshot.example/v1" }, credentials: [{ id: "c-m1", label: "main" }], models: ["kimi-k3"] },
];
const targets = { sonnet: [["anthropic", "claude-sonnet-5-6", 30], ["bedrock-eu", "anthropic.claude-sonnet-5-6", 20], ["zhipu", "glm-5", 10]], "gpt-mini": [["openai", "gpt-5.4-mini", 1]], embeddings: [["openai", "text-embedding-3-large", 1]], glm: [["zhipu", "glm-5", 1]], "cellar-llama": [["llama-in-the-cellar", "llama-4-scout", 1]], opus: [["bedrock-eu", "anthropic.claude-opus-5-6", 1], ["anthropic", "claude-opus-5-6", 1]], reasoner: [["deepseek", "deepseek-r3", 20], ["moonshot", "kimi-k3", 10]], draft: [["deepseek", "deepseek-v4", 1], ["openai", "gpt-5.4-mini", 1]] } as const;
const shares: Record<string, number[]> = { opus: [3, 1], draft: [70, 30] };
const routes: Route[] = Object.entries(targets).map(([name, ts], i) => ({ id: `r-${i}`, name, description: i ? "" : "The writing assistant's model, with glm behind it", kind: name === "embeddings" ? "embedding" : "chat", strategy: name === "sonnet" || name === "reasoner" ? "priority" : "weighted", stickiness: "session", queue_limit: i ? 0 : 20, queue_wait_ms: 5000, targets: ts.map(([provider, model, priority], k) => ({ provider, model, priority, weight: shares[name]?.[k] ?? 1 })) }));
const statusOf = (name: string): TargetStatus[] =>
  (targets[name as keyof typeof targets] ?? []).flatMap(([provider, model, priority], i) => {
    const p = providers.find((x) => x.name === provider)!;
    if (p.disabled) return [];
    const resting = provider === "zhipu";
    return p.credentials!.filter((c) => !c.disabled).map((c) => ({ provider, model, credential: c.label, priority, weight: 1, available: !resting, ...(resting ? { unavailable_reason: "rate_limit_cooldown", cooling_until: at(0, -0.05) } : {}), ttft_ms: 640 + i * 300, tokens_per_second: 71 - i * 20, samples: 180 }));
  });
const budgets: Budget[] = [
  { subject: "application:app-reader", name: "Reading room", limits: [{ window: "month", max: "400", spent: "371.42", reserved: "1.20" }, { window: "day", max: "30", spent: "8.10" }] },
  { subject: "member:m-tomas", name: "Tomás Ortega", limits: [{ window: "month", max: "50", spent: "50.31" }] },
  { subject: "project:prj-catalogue", name: "Winter catalogue", limits: [{ window: "total", max: "1200", spent: "310" }] },
];
const quotas: Quota[] = [
  { provider: "zhipu", provider_id: "p-zhipu", credential: "coding-plan", credential_id: "c-z1", plan: "pro", windows: [{ name: "5h", used: 88, limit: 100, unit: "%", resets_at: at(0, -2) }, { name: "week", used: 41, limit: 100, unit: "%", resets_at: at(-4) }], read_at: at(0, 0.1) },
  { provider: "openai", provider_id: "p-openai", credential: "team", credential_id: "c-o1", balance: 31.4, currency: "USD", estimated: true, low_balance: 10, read_at: at(0, 0.1) },
  { provider: "anthropic", provider_id: "p-anthropic", credential: "main", credential_id: "c-a1", error: "the vendor answered 503 Service Unavailable" },
];
const status: Status = { routes: routes.length, problems: ["route cellar-llama: target llama-in-the-cellar/llama-4-scout names no usable provider"], budgets: true, mcp: true };
const proxies: Proxy[] = [
  { id: "px-1", name: "frankfurt", url: "http://proxy-fra.example.com:3128", username: "weir", has_password: true, state: "up", check: { at: at(0, 0.02), ok: true, latency_ms: 84, ip: "203.0.113.40", country: "DE" }, providers: ["anthropic"], created_at: at(100), updated_at: at(3) },
  { id: "px-2", name: "osaka", url: "socks5://proxy-osa.example.com:1080", has_password: false, state: "down", down_since: at(0, 5), failures: 9, check: { at: at(0, 0.02), ok: false, error: "connect: connection refused" }, providers: [], created_at: at(90), updated_at: at(5) },
];
const price = { rates: { input_tokens: "3", output_tokens: "15", cache_read_tokens: "0.3", cache_write_5m_tokens: "3.75" } };
const models: Model[] = [{ name: "claude-sonnet-5-6", price, context_window: 200_000, max_output_tokens: 64_000, updated_at: at(8) }, { name: "llama-4-scout", context_window: 131_072, updated_at: at(20) }];
const presets: Preset[] = [["anthropic", "Anthropic", "messages"], ["openai", "OpenAI", "responses"], ["zhipu", "Zhipu AI", "chat"]].map(([id, name, dialect]) => ({ id, name, endpoints: { [dialect]: `https://api.${id}.example/v1` }, web_search: { [dialect]: "native" } } as Preset)).concat({ id: "bedrock", name: "Amazon Bedrock" }); // Bedrock's address depends on the region
const presetModels: PresetModel[] = [["anthropic", "claude-sonnet-5-6", "claude-sonnet"], ["anthropic", "claude-haiku-5-5", "claude-haiku"], ["openai", "gpt-5.4-mini", "gpt-mini"], ["zhipu", "glm-5", "glm"]].map(([preset, model, route], i) => ({ preset, model, route, info: { name: model, context: 200_000, output: 64_000, reasoning: i !== 2, tool_call: true, input_modalities: ["text", "image"] }, price, listed_price: price, charged: price, currency: "USD", source: "https://example.com/pricing", checked: date(12), price_source: i ? "preset" : "custom", routes: i === 0 ? ["sonnet"] : [] }));
const policies: SafetyPolicy[] = [{ id: "pol-1", name: "Reading room", description: "What visitors may not send out", disabled: false, check_request: true, check_response: true, word_lists: [{ name: "patrons", action: "mask", words: ["patron number"] }], detectors: { email: "mask", card: "block" }, moderation: "log" }];
const servers: MCPServer[] = [{ id: "mcp-1", name: "catalogue", description: "Looks up books and shelves", url: "https://mcp.example.com/catalogue", enabled: true, has_token: true, header_names: ["X-Branch"], timeout_ms: 30_000, max_result_bytes: 1_048_576, rpm: 120, log_arguments: false, created_at: at(50), updated_at: at(2) }];
const calls: MCPCall[] = [["search_books", "ok", 412], ["reserve_copy", "tool_error", 1310], ["search_books", "timeout", 30_000]].map(([tool, outcome, ms], i) => ({ id: `call-${i}`, created_at: at(i * 0.2, 1), application_id: "app-reader", member_id: "m-tomas", server: "catalogue", tool: String(tool), outcome: outcome as MCPCall["outcome"], request_bytes: 220, result_bytes: i === 2 ? 0 : 5820, duration_ms: Number(ms) }));
const alerts: Alert[] = [{ id: "al-1", name: "On call", url: "https://hooks.example.com/weir", format: "slack", events: ["credential.disabled", "budget.threshold"], enabled: true }, { id: "al-2", name: "Archive", url: "https://archive.example.com/weir", format: "standard", enabled: false, has_secret: true }];
const audit: AuditEntry[] = [
  { id: "a-1", created_at: at(0.2), actor_member_id: "m-lin", action: "update", resource: "provider", resource_id: "0193c1d2-7a10-7c44-9d0e-51b2a4c8e604", detail: { name: "llama-in-the-cellar", previous_name: "cellar-llama", credential_changed: true, set_name: true, set_disabled: true, set_disabled_reason: true } },
  { id: "a-2", created_at: at(1.3), actor_member_id: "m-lin", actor_key_id: "k-01kd4x7m", action: "create", resource: "key", resource_id: "k-01kd4x8n", detail: { name: "Claude Code, Tomás", member_id: "m-tomas", application_id: "app-reader", project_id: "prj-catalogue", admin: false, end_users: false, revoked: false, disabled: false, allowed: ["sonnet"], deny_all: false, max_concurrency: 0, revision: 41 } },
  { id: "a-3", created_at: at(1.6), actor_member_id: "m-lin", action: "update", resource: "key", resource_id: "k-01kd4x9p", detail: { name: "search service", member_id: "m-aki", previous_member_id: "m-tomas", application_id: "app-search", project_id: null, admin: false, end_users: false, revoked: false, disabled: true, allowed: null, deny_all: false, max_concurrency: 0, revision: 40 } },
  { id: "a-4", created_at: at(2), actor_member_id: "m-lin", action: "delete", resource: "route", resource_id: "0193c1d2-7a10-7c44-9d0e-51b2a4c8e777", detail: { name: "old-draft" } },
  { id: "a-5", created_at: at(3), actor_member_id: "m-lin", action: "put", resource: "budget", resource_id: "application:app-reader", detail: { limits: [{ window: "month", max: "400" }, { window: "day", max: "30" }] } },
  { id: "a-6", created_at: at(4), actor_member_id: "m-tomas", action: "update_profile", resource: "member", resource_id: "m-tomas", detail: { avatar: true } },
  // Of a member who was deleted, and of a newer weir.
  { id: "a-7", created_at: at(6), actor_member_id: "0193b0aa-5a10-7c44-9d0e-000000000009", action: "archive", resource: "notebook", resource_id: "nb-1", detail: { shelf: "north" } },
  { id: "a-8", created_at: at(9), action: "disable", resource: "member", resource_id: "m-ines", detail: { name: "Inês Carvalho", reason: "ward user disabled", ward_user_id: "u-ines" } },
  { id: "a-9", created_at: at(12), actor_member_id: "m-lin", action: "password", resource: "member", resource_id: "m-tomas" },
];

// What was asked, by whom and where it went, a line of traffic each.
const traffic = [
  { application: "app-reader", route: "sonnet", provider: "anthropic", credential: "main", model: "claude-sonnet-5-6", member: "m-tomas", project: "prj-catalogue", weight: 90, fail: 0.012, cost: 0.021, ms: 4200 },
  { application: "app-reader", route: "sonnet", provider: "zhipu", credential: "coding-plan", model: "glm-5", member: "m-tomas", project: "prj-catalogue", weight: 16, fail: 0.02, cost: 0.004, ms: 3100 },
  { application: apps[0].id, route: "gpt-mini", provider: "openai", credential: "team", model: "gpt-5.4-mini", member: "m-aki", project: "", weight: 44, fail: 0.004, cost: 0.002, ms: 1500 },
  { application: "app-search", route: "embeddings", provider: "openai", credential: "team", model: "text-embedding-3-large", member: "m-aki", project: "prj-lakeside", weight: 61, fail: 0.001, cost: 0.0002, ms: 260 },
  { application: apps[0].id, route: "glm", provider: "zhipu", credential: "coding-plan", model: "glm-5", member: "m-lin", project: "", weight: 9, fail: 0.015, cost: 0.004, ms: 2900 },
  { application: "app-night", route: "cellar-llama", provider: "", credential: "", model: "", member: "m-ines", project: "", weight: 5, fail: 1, cost: 0, ms: 0 },
  { application: "app-reader", route: "sonnet", provider: "bedrock-eu", credential: "eu-central-1", model: "anthropic.claude-sonnet-5-6", member: "m-tomas", project: "prj-catalogue", weight: 23, fail: 0.01, cost: 0.023, ms: 4600 },
  { application: "app-reader", route: "opus", provider: "bedrock-eu", credential: "eu-west-3", model: "anthropic.claude-opus-5-6", member: "m-aki", project: "prj-catalogue", weight: 14, fail: 0.01, cost: 0.094, ms: 9800 },
  { application: apps[0].id, route: "opus", provider: "anthropic", credential: "main", model: "claude-opus-5-6", member: "m-lin", project: "", weight: 6, fail: 0.02, cost: 0.09, ms: 9100 },
  { application: apps[0].id, route: "reasoner", provider: "deepseek", credential: "team", model: "deepseek-r3", member: "m-aki", project: "", weight: 27, fail: 0.02, cost: 0.006, ms: 12000 },
  { application: "app-search", route: "reasoner", provider: "moonshot", credential: "main", model: "kimi-k3", member: "m-aki", project: "prj-lakeside", weight: 8, fail: 0.09, cost: 0.008, ms: 8700 },
  { application: apps[0].id, route: "draft", provider: "deepseek", credential: "team", model: "deepseek-v4", member: "m-lin", project: "prj-catalogue", weight: 31, fail: 0.006, cost: 0.0011, ms: 2100 },
  { application: apps[0].id, route: "draft", provider: "openai", credential: "team", model: "gpt-5.4-mini", member: "m-lin", project: "prj-catalogue", weight: 13, fail: 0.004, cost: 0.002, ms: 1500 },
];
type Line = (typeof traffic)[number];
const names: Record<string, (id: string) => string | undefined> = { application: (id) => apps.find((a) => a.id === id)?.name, member: (id) => members.find((m) => m.id === id)?.name, project: (id) => projects.find((p) => p.id === id)?.name };
const dimension = (l: Line, day: string, by: string): string => (by === "day" ? day : by === "key" ? "k-01kd4x8n" : by === "session" ? `ses-${l.member.slice(2)}` : String(l[by as keyof Line] ?? ""));

function usage(q: URLSearchParams): Summary {
  const from = q.get("from") ?? date(29);
  const to = q.get("to") ?? date(-1);
  const by = q.get("by") ?? "model";
  const split = q.get("split") ?? "";
  const rows = new Map<string, UsageRow & { ms: number }>();
  for (let i = 0; i < 190; i++) {
    const day = date(i);
    if (day < from || day >= to) continue;
    traffic.forEach((l, k) => {
      if (["member", "application", "project"].some((d) => q.has(d) && q.get(d) !== l[d as keyof Line])) return;
      const week = new Date(day).getUTCDay() % 6 === 0 ? 0.35 : 1;
      const n = Math.round(l.weight * (1.12 - i / 420) * week * (0.75 + ((i * 7 + k * 5) % 11) / 20) * (i === 0 ? 0.4 : 1) * (i === 13 && k === 0 ? 3.4 : 1));
      const group = dimension(l, day, by);
      const part = split && dimension(l, day, split);
      const id = `${group}\n${part}`;
      const r = rows.get(id) ?? { group, name: names[by]?.(group), ...(split ? { split: part, split_name: names[split]?.(part) } : {}), requests: 0, errors: 0, input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, output_tokens: 0, cost: "0", ttft_p50_ms: 0, duration_p50_ms: 0, duration_p95_ms: 0, ms: 0 };
      r.requests += n;
      r.errors += Math.round(n * l.fail);
      r.input_tokens += n * 900;
      r.cache_read_tokens += n * (k < 2 ? 2100 : 300);
      r.cache_write_tokens += n * (k < 2 ? 240 : 0);
      r.output_tokens += n * (l.route === "embeddings" ? 0 : 420);
      r.cost = (Number(r.cost) + n * l.cost).toFixed(6);
      r.ms += n * l.ms * (0.9 + ((i * 3) % 7) / 20);
      r.duration_p50_ms = Math.round(r.ms / r.requests);
      r.ttft_p50_ms = Math.round(r.duration_p50_ms * 0.28);
      r.duration_p95_ms = r.duration_p50_ms * 4;
      rows.set(id, r);
    });
  }
  const out = [...rows.values()].map(({ ms, ...r }) => ({ ...r, duration_p50_ms: Math.round(ms / r.requests) })).sort((a, b) => b.requests - a.requests);
  return { from, to, rows: out, total_cost: out.reduce((n, r) => n + Number(r.cost), 0).toFixed(6), total_requests: out.reduce((n, r) => n + r.requests, 0) };
}

const events: RoutingEvent[] = [{ action: "retry", reason: "rate_limit", provider: "anthropic", credential: "main", model: "claude-sonnet-5-6", status: 429, wait_ms: 800 }, { action: "skip", reason: "cooldown", provider: "zhipu", credential: "coding-plan", model: "glm-5" }];
const records: UsageRecord[] = Array.from({ length: 160 }, (_, i) => {
  const l = traffic[(i * 5) % traffic.length];
  const kind = l.provider === "" ? "disabled" : i % 23 === 7 ? "rate_limit" : i % 31 === 9 ? "context_window" : "";
  return { id: `req-${i}`, created_at: at(i * 0.13, i % 5), member_id: l.member, route: l.route, provider: l.provider, credential: l.credential, upstream_model: l.model, stream: true, status: kind ? (kind === "rate_limit" ? 429 : kind === "disabled" ? 503 : 400) : 200, ...(kind ? { error_kind: kind } : {}), attempts: i % 9 ? 1 : 2, ...(i % 9 ? {} : { routing_events: events }), input_tokens: 900 + i * 13, cache_read_tokens: i % 3 ? 2100 : 0, output_tokens: kind ? 0 : 420 + i * 3, cost: kind ? "0" : (l.cost * (1 + (i % 4) / 3)).toFixed(6), ttft_ms: Math.round(l.ms * 0.28), duration_ms: Math.round(l.ms * (0.5 + (i % 9) / 3)), ...(i === 4 ? { unpriced: true, cost: "0", cost_status: "unknown" as const } : i === 6 ? { unpriced: true, cost: "0.123456", cost_status: "estimated" as const } : {}), ...(i === 2 ? { status: 499, error_kind: "canceled", cost_status: "estimated" as const, cost_may_be_low: true } : i === 3 ? { status: 0, error_kind: "interrupted", cost: "0", output_tokens: 0, cost_status: "unknown" as const } : {}), ...(i === 5 ? { safety: [{ policy: "Reading room", rule: "email", stage: "request" as const, action: "mask" as const, count: 2 }] } : {}) };
});
const capacity: CredentialCapacity[] = providers.flatMap((p) => (p.credentials ?? []).map((c, i) => ({ provider_id: p.id, provider: p.name, credential_id: c.id, credential: c.label, max_concurrency: c.max_concurrency ?? 0, ...(c.max_concurrency ? { in_flight: 11 - i } : {}), disabled: !!(p.disabled || c.disabled) })));

const me = (role: string): Me => ({ member: members[role === "member" ? 1 : 0], key: undefined, application: { id: apps[0].id, name: apps[0].name }, password: true });
const options: KeyOptions = { models: Object.keys(targets), default_rpm: 60, default_tpm: 0 };

function answer(method: string, url: URL): unknown {
  const p = decodeURIComponent(url.pathname).replace(/^\/weir\/v1\//, "");
  const q = url.searchParams;
  if (method !== "GET") return {};
  if (p === "me/usage" || p === "admin/usage") return usage(q);
  if (p === "me/keys") return { keys: keys.slice(1, 2) };
  if (p === "me/budgets") return { budgets: budgets.slice(1, 2) };
  if (p === "me/key-options") return options;
  const path = p.replace(/^admin\//, "");
  const [, kind, name, rest = ""] = /^([\w-]+)\/([^/]+)(\/.+)?$/.exec(path) ?? [];
  if (path === "usage/recent") return { requests: records.filter((r) => ["member"].every((k) => !q.get(k) || r[`${k}_id` as "member_id"] === q.get(k))).slice(0, Number(q.get("limit") ?? 50)) };
  if (path === "routing/recent") return { requests: records.filter((r) => r.routing_events && (!q.get("route") || r.route === q.get("route"))) };
  if (path === "models/unpriced") return { targets: [{ route: "cellar-llama", provider: "llama-in-the-cellar", model: "llama-4-scout", fallback: false, partial: false, refused: "all" }, { route: "sonnet", provider: "bedrock-eu", model: "eu.anthropic.claude-sonnet-5-6", fallback: false, partial: true, refused: "all" }, { route: "sonnet", provider: "anthropic", model: "claude-sonnet-preview", fallback: true, partial: false, refused: "web_search" }, { route: "sonnet", provider: "anthropic", model: "claude-sonnet-5-6", fallback: false, partial: false, refused: "web_search" }] };
  if (path === "presets/models") return { models: presetModels };
  if (path.startsWith("catalog/models/")) return { name: path.slice(15), info: { name: "Claude Sonnet 5.6" }, price, context_window: 200_000, max_output_tokens: 64_000 };
  if (kind === "providers") {
    const x = providers.find((x) => x.name === name);
    if (rest === "/quota") return { quotas: quotas.filter((q) => q.provider === name) };
    if (rest === "/models/upstream") return { models: (x?.models ?? []).map((id) => ({ id })) };
    return x;
  }
  if (kind === "routes") return rest === "/status" ? { status: statusOf(name), queued: name === "sonnet" ? 3 : 0, queue_limit: 20 } : routes.find((r) => r.name === name);
  if (kind === "mcp-servers") return rest === "/grants" ? { grants: [{ server_id: name, application_id: "app-reader", tools: ["search_books"], updated_at: at(4) }] } : { tools: [{ name: "search_books", title: "Search books", description: "Finds books by title, author or shelf mark", annotations: { readOnlyHint: true } }, { name: "reserve_copy", description: "Puts a copy aside for a patron", annotations: { destructiveHint: false } }], read_at: at(0.1), protocol_version: "2025-11-25" };
  const lists: Record<string, object> = {
    providers: { providers }, routes: { routes }, members: { members }, apps: { apps }, projects: { projects }, budgets: { budgets }, proxies: { proxies }, alerts: { endpoints: alerts }, "safety-policies": { policies }, "mcp-servers": { servers }, "mcp-calls": { calls: calls.filter((c) => !q.get("outcome") || c.outcome === q.get("outcome")) },
    models: { models }, presets: { presets }, audit: { entries: audit.filter((e) => ["action", "resource"].every((k) => !q.get(k) || e[k as "action"] === q.get(k)) && (!q.get("actor") || e.actor_member_id === q.get("actor")) && e.created_at >= (q.get("from") ?? "") && e.created_at < (q.get("to") ?? "9")) }, quota: { quotas }, status, catalog: { sources: [{ source: "models.dev", models: 1840, synced_at: at(0.3) }], models: 1840 }, capacity: { credentials: capacity, as_of: at(0) },
    keys: { keys: keys.filter((k) => !q.get("member") || k.member_id === q.get("member")) },
  };
  return lists[path];
}

// empty is what a weir that has just started answers.
function empty(path: string, v: object): object {
  if (path.endsWith("/status")) return { ...v, routes: 0, problems: [], status: [] };
  if (path.endsWith("/presets")) return v;
  return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, Array.isArray(x) ? [] : k === "total_requests" || k === "models" ? 0 : k === "total_cost" ? "0" : x]));
}

const json = (res: ServerResponse, v: unknown, status = 200) => {
  res.statusCode = status;
  res.setHeader("Content-Type", "application/json");
  res.end(JSON.stringify(v));
};

// api is weir's admin API alone. A state other than the usual is in the
// address, as /look-error/weir/v1/me. bridge's preview has it too.
export const api: Connect.NextHandleFunction = (req, res, next) => {
  const url = new URL(req.url ?? "/", `http://${req.headers.host}`);
  const [, picked, path] = /^(?:\/look-(\w+))?(\/weir\/v1\/.*)$/.exec(url.pathname) ?? [];
  if (!path) return next();
  const state = picked === "viewer" ? "member" : picked;
  url.pathname = path;
  if (path === "/weir/v1/auth/methods") return json(res, { password: true, ward: { issuer: url.origin, client_id: "look" } });
  if (state === "denied") return json(res, { title: "no role in weir's app at ward" }, 403);
  if (path === "/weir/v1/me") return json(res, me(state ?? ""));
  if (state === "slow" || (state === "partial" && path.endsWith("/quota"))) return;
  if (state === "error" || (state === "partial" && url.searchParams.get("by") === "route" && url.searchParams.get("split") === "day")) return json(res, { title: "the database did not answer" }, 500);
  if (state === "member" && path.startsWith("/weir/v1/admin/")) return json(res, { title: "an admin key is needed" }, 403);
  const found = answer(req.method ?? "GET", url);
  if (found === undefined) return json(res, { title: "not found" }, 404);
  json(res, state === "empty" ? empty(path, found as object) : found);
};

export function mock(): Plugin {
  const handle: Connect.NextHandleFunction = (req, res, next) => {
    const url = new URL(req.url ?? "/", `http://${req.headers.host}`);
    // The API's requests carry no cookies: the state goes in their address.
    const picked = /(?:^|; )look=(\w+)/.exec(req.headers.cookie ?? "")?.[1];
    if (url.pathname === "/oauth2/apps") return json(res, wardApps(url));
    if (url.pathname.startsWith(`/oauth2/apps/${shop}/icon/`)) return void res.writeHead(200, { "Content-Type": "image/svg+xml" }).end(wardIcon);
    if (url.pathname.startsWith("/oauth2/apps/")) return void res.writeHead(404).end();
    if (url.pathname === "/config.json") return json(res, { server: picked ? `/look-${picked}/` : "/" });
    if (url.pathname === "/v1/me/organizations") return json(res, { organizations: [{ organization: { organizationId: "org-lakeside", name: "Lakeside Research Library" } }] });
    api(req, res, next);
  };
  return {
    name: "weir-mock",
    configureServer: (server) => void server.middlewares.use(handle),
    configurePreviewServer: (server) => void server.middlewares.use(handle),
  };
}
