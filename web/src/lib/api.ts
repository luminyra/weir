import { serverURL } from "./server";

// The console is deployed apart from weir. config.json, beside
// index.html, names the weir it talks to; without it, or without a
// server in it, the console calls its own origin, as when one reverse
// proxy serves both. A server with a path, such as
// https://example.com/weir/, prefixes the API's paths.
let root = new URL("/", window.location.href);

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

export interface ConsoleConfig {
  server: string;
}

export const cookieSession = "@session";
let token = "";

export function setToken(value: string) {
  token = value;
}

// config reads config.json and points the API at its server.
export async function config(): Promise<ConsoleConfig> {
  const res = await fetch(new URL("config.json", document.baseURI), { cache: "no-store" });
  // No config.json means the console's own origin. A host that answers
  // every path with index.html, as single-page hosts and the dev server
  // do, says so with an HTML page rather than a 404.
  const json = res.headers.get("content-type")?.includes("json") ?? false;
  if (res.status === 404 || (res.ok && !json)) return { server: root.href };
  if (!res.ok) throw new ApiError(res.status, res.statusText);
  const cfg: Partial<ConsoleConfig> = await res.json();
  if (cfg.server) root = serverURL(cfg.server, window.location.href);
  return { server: root.href };
}

type Query = Record<string, string | number | boolean | undefined>;

function url(path: string, query?: Query): URL {
  const u = new URL(path.replace(/^\//, ""), root);
  for (const [k, v] of Object.entries(query ?? {})) {
    if (v !== undefined && v !== "") u.searchParams.set(k, String(v));
  }
  return u;
}

export async function request<T>(method: string, path: string, body?: unknown, query?: Query): Promise<T> {
  const headers: Record<string, string> = token && token !== cookieSession ? { Authorization: `Bearer ${token}` } : { "X-Weir-Console": "1" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(url(path, query), {
    method,
    headers,
    credentials: token && token !== cookieSession ? "omit" : "same-origin",
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  if (!res.ok) throw new ApiError(res.status, errorMessage(text) || res.statusText);
  return (text ? JSON.parse(text) : undefined) as T;
}

// weir answers errors as problem details ({title, status, detail}).
export function errorMessage(text: string): string {
  try {
    const v = JSON.parse(text);
    return String(v?.detail || v?.title || v?.error?.message || v?.message || text);
  } catch {
    return text.trim();
  }
}

export const api = {
  get: <T>(path: string, query?: Query) => request<T>("GET", path, undefined, query),
  post: <T>(path: string, body?: unknown) => request<T>("POST", path, body ?? {}),
  put: <T>(path: string, body: unknown) => request<T>("PUT", path, body),
  patch: <T>(path: string, body: unknown) => request<T>("PATCH", path, body),
  del: (path: string) => request<void>("DELETE", path),
};

export const enc = encodeURIComponent;

// A page of a list: the items under their list's name and, when more
// follow, the cursor of the next page.
export type Page = Record<string, unknown> & { next?: string };

// listAll reads every page of a list that stays small, such as members
// or providers, up to listCap pages of 200. A list longer than that comes
// back cut short, marked truncated, with a warning in the console.
export const listCap = 50;

export type Listed<T> = T[] & { truncated?: boolean };

export async function listAll<T>(path: string, name: string, query: Query = {}): Promise<Listed<T>> {
  const out: Listed<T> = [];
  let after = "";
  for (let i = 0; i < listCap; i++) {
    const page = await api.get<Page>(path, { ...query, limit: 200, after });
    out.push(...((page[name] as T[] | undefined) ?? []));
    if (!page.next) return out;
    after = page.next;
  }
  out.truncated = true;
  console.warn(`weir: ${path} has more than ${out.length} ${name}; only the first ${out.length} are shown`);
  return out;
}

// me checks a token and returns who it belongs to; every request after
// it carries the token.
export async function me(value: string): Promise<Me> {
  setToken(value);
  try {
    return await api.get<Me>("/weir/v1/me");
  } catch (e) {
    setToken("");
    throw e;
  }
}

// --- shapes of weir's management API ---

export interface Member {
  ward_user_id?: string;
  id: string;
  max_concurrency?: number;
  name: string;
  role: "admin" | "member";
  disabled: boolean;
  email?: string;
  // avatar is the member's picture as a data: URL.
  avatar?: string;
  created_at: string;
}

export interface Key {
  id: string;
  max_concurrency?: number;
  name: string;
  member_id: string;
  application_id: string;
  project_id?: string;
  admin: boolean;
  allowed?: string[];
  deny_all?: boolean;
  rpm: number;
  tpm: number;
  expires_at?: string;
  revoked_at?: string;
  // disabled keys are refused until enabled again; unlike revoking, it
  // can be undone.
  disabled?: boolean;
  last_used_at?: string;
  created_at: string;
}

export interface Me {
  member: Member;
  key?: Key;
  application?: { id: string; name: string };
  ward?: unknown;
  // password says whether the member has a console password of their
  // own; absent where weir offers no password sign-in.
  password?: boolean;
}

export interface Application {
  id: string;
  max_concurrency?: number;
  name: string;
  disabled: boolean;
  allowed: string[];
  allowed_providers?: string[];
  created_at: string;
}

export interface Project {
  id: string;
  name: string;
  created_at: string;
}

export interface Credential {
  id: string;
  label: string;
  weight?: number;
  max_concurrency?: number;
  min_interval_ms?: number;
  search_min_interval_ms?: number;
  disabled?: boolean;
  disabled_reason?: string;
  disabled_by?: string;
  // price_rate multiplies the cost of the credential's requests, as a
  // decimal; absent is 1.
  price_rate?: string;
  spend_cap?: SpendCap;
  // spent is what the credential has spent in its cap's current window,
  // in USD, when it has a cap; capped_until is when it may run again
  // while it is over the cap.
  spent?: string;
  capped_until?: string;
  balance?: Balance;
}

// Balance is what an admin says a credential's account had left at since,
// in USD or CNY; weir subtracts what the credential spends from then on.
export interface Balance {
  amount: string;
  currency?: string;
  low?: string;
  since?: string;
}

// SpendCap stops a credential once it has spent amount (USD) in window:
// day, week, month or a duration such as 5h.
export interface SpendCap {
  amount: string;
  window: string;
}

// Proxy is a named upstream proxy that providers use by ID.
export interface Proxy {
  id: string;
  name: string;
  url: string;
  username?: string;
  has_password: boolean;
  description?: string;
  check?: ProxyCheck;
  // state is what the background checks found: down after two failed
  // tests in a row, which takes its providers out, up again after one
  // success, unknown before the first test.
  state: "up" | "down" | "unknown";
  down_since?: string;
  failures?: number;
  // providers are the names of the providers that use it.
  providers: string[];
  created_at: string;
  updated_at: string;
}

// ProxyCheck is what the last test of a proxy found.
export interface ProxyCheck {
  at: string;
  ok: boolean;
  latency_ms?: number;
  ip?: string;
  country?: string;
  error?: string;
}

export interface Provider {
  id: string;
  name: string;
  preset?: string;
  endpoints?: Record<string, string>;
  resolved_endpoints?: Record<string, string>;
  credentials?: Credential[];
  headers?: Record<string, string>;
  options?: Record<string, string>;
  proxy?: string;
  proxy_id?: string;
  // proxy_down is set while the pool proxy is down: the provider takes
  // no requests until it is back.
  proxy_down?: boolean;
  disabled?: boolean;
  disabled_reason?: string;
  disabled_by?: string;
  no_probe?: boolean;
  quota?: unknown;
  rewrite?: unknown[];
  web_search?: WebSearch | null;
  has_credential?: boolean;
  // models are the models the provider offers; none means any.
  models?: string[];
}

// WebSearch is how a provider serves requests that ask to search the web.
export interface WebSearch {
  mode?: "native" | "off" | "reject";
  adapter?: string;
  options?: Record<string, unknown>;
}

export interface Preset {
  id: string;
  name: string;
  auth?: string;
  platform?: string;
  endpoints: Record<string, string>;
  options?: string[];
  quota?: string;
  web_search?: Record<string, string>;
}

export interface Target {
  provider?: string;
  model?: string;
  route?: string;
  priority?: number;
  weight?: number;
}

export interface Route {
  id: string;
  name: string;
  description?: string;
  kind: string;
  strategy: string;
  stickiness: string;
  queue_limit?: number;
  queue_wait_ms?: number;
  targets: Target[];
  rewrite?: unknown[];
}

export interface TargetStatus {
  provider: string;
  model: string;
  credential?: string;
  via?: string[];
  priority?: number;
  weight?: number;
  available: boolean;
  unavailable_reason?: string;
  cooling_until?: string;
  rate_limited?: boolean;
  ttft_ms?: number;
  tokens_per_second?: number;
  samples?: number;
}

export interface Model {
  name: string;
  price?: Record<string, unknown>;
  context_window?: number;
  max_output_tokens?: number;
  updated_at?: string;
}

export interface Limit {
  window: string;
  max: string;
  spent?: string;
  reserved?: string;
}

export interface Budget {
  subject: string;
  name?: string;
  limits: Limit[];
}

export interface UsageRow {
  group: string;
  name?: string;
  // split and split_name are the second dimension of a split summary.
  split?: string;
  split_name?: string;
  requests: number;
  errors: number;
  input_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  output_tokens: number;
  cost: string;
  ttft_p50_ms: number;
  duration_p50_ms: number;
  duration_p95_ms: number;
}

export interface Summary {
  from: string;
  to: string;
  rows: UsageRow[];
  total_cost: string;
  total_requests: number;
}

export interface CredentialCapacity {
  provider_id: string;
  provider: string;
  credential_id?: string;
  credential?: string;
  max_concurrency: number;
  in_flight?: number;
  disabled: boolean;
}

export interface RoutingEvent {
  action: "skip" | "retry" | "wait";
  reason: string;
  provider: string;
  credential?: string;
  model: string;
  status?: number;
  wait_ms?: number;
}

export interface UsageRecord {
  id: string;
  created_at: string;
  member_id?: string;
  key_id?: string;
  route?: string;
  provider?: string;
  credential?: string;
  upstream_model?: string;
  client_dialect?: string;
  stream?: boolean;
  status: number;
  error_kind?: string;
  attempts: number;
  routing_events?: RoutingEvent[];
  input_tokens: number;
  cache_read_tokens: number;
  output_tokens: number;
  cost: string;
  ttft_ms?: number;
  duration_ms: number;
  unpriced?: boolean;
}

export interface AuditEntry {
  id: string;
  created_at: string;
  actor_key_id?: string;
  actor_member_id?: string;
  action: string;
  resource: string;
  resource_id?: string;
  detail?: unknown;
}

export interface QuotaWindow {
  name: string;
  used: number;
  limit: number;
  unit?: string;
  resets_at?: string;
}

export interface Quota {
  provider_id?: string;
  credential_id?: string;
  provider?: string;
  credential?: string;
  source?: string;
  windows?: QuotaWindow[];
  balance?: number;
  currency?: string;
  // estimated: the balance is an admin's less the spending since.
  estimated?: boolean;
  low_balance?: number;
  // plan is the subscription the vendor names, such as plus or max.
  plan?: string;
  exhausted?: boolean;
  rests_until?: string;
  read_at?: string;
  error?: string;
}

export interface Alert {
  id: string;
  name: string;
  url: string;
  format: string;
  events?: string[];
  // enabled turns the endpoint on; a disabled one is sent nothing.
  enabled: boolean;
  has_secret?: boolean;
}


// Price is a toll price: rates in USD per million of each meter.
export interface Price {
  rates?: Record<string, string>;
  tiers?: { above: number; on?: string[]; rates: Record<string, string> }[];
  service_tiers?: Record<string, unknown>;
}

// PresetModel is a built-in model of a provider preset, with the price
// weir charges for it now and where that price comes from.
export interface PresetModel {
  preset: string;
  model: string;
  route: string;
  kind?: string;
  info: { name?: string; context?: number; output?: number; input_modalities?: string[]; reasoning?: boolean; tool_call?: boolean };
  price?: Price;
  currency: string;
  listed_price?: Price;
  source: string;
  checked: string;
  charged?: Price;
  price_source?: "custom" | "catalog_file" | "synced" | "preset" | "litellm_file";
  routes?: string[];
}
