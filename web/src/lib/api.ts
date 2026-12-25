import { shareLook } from "@luminyra/console/lib/look";
import { serverURL } from "@luminyra/console/lib/server";

import { actThrough, bearer, type Host, SessionOver, type WardProvider } from "./ward";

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

// These stand in for a key where the session keeps the credential itself:
// the password session's cookie, and the tokens of a sign-in at ward.
export const cookieSession = "@session";
export const wardSession = "@ward";
let token = "";

// proxied says that this console is embedded in a page that passes weir's admin
// API on, and nothing else of weir.
let proxied = false;

// gateway is where clients reach weir: where the console does, as weir serves
// the model APIs beside the admin API. In a page that passes the admin API on,
// weir's own address is not known.
export const gateway = () => (proxied ? undefined : root.href);

// mcpEndpoint is where MCP clients reach weir.
export const mcpEndpoint = () => gateway() && new URL("mcp", root).href;

// settled is the configuration in force.
export const settled = (): ConsoleConfig => ({ server: root.href });

// connect takes the place of config.json and of signing in, in a page that this
// console is embedded in: the session is one at ward, which that page keeps.
export function connect(to: Host) {
  root = new URL(to.server);
  proxied = root.origin === window.location.origin;
  token = wardSession;
  actThrough(to);
}

// authorization is the bearer token of a request, empty for a password
// session. A ward session that cannot be renewed is over, as on a 401.
async function authorization(): Promise<string> {
  if (token === cookieSession) return "";
  if (token !== wardSession) return token;
  try {
    return await bearer();
  } catch (e) {
    throw e instanceof SessionOver ? new ApiError(401, e.message) : e;
  }
}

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
  if (res.status === 404 || (res.ok && !json)) {
    shareLook();
    return { server: root.href };
  }
  if (!res.ok) throw new ApiError(res.status, res.statusText);
  const cfg: Partial<ConsoleConfig & { look_domain: string }> = await res.json();
  shareLook(cfg.look_domain);
  if (cfg.server) root = serverURL(cfg.server, window.location.href);
  return { server: root.href };
}

// SignInMethods are how weir signs members in besides keys.
export interface SignInMethods {
  password: boolean;
  ward: WardProvider | null;
}

// signInMethods asks weir how it signs members in, before anyone has. A
// weir too old to say takes passwords and keys.
export async function signInMethods(): Promise<SignInMethods> {
  const res = await fetch(url("/weir/v1/auth/methods"), { credentials: "omit", cache: "no-store" });
  if (res.status === 404) return { password: true, ward: null };
  if (!res.ok) throw new ApiError(res.status, errorMessage(await res.text()) || res.statusText);
  return res.json();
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
  const auth = await authorization();
  const headers: Record<string, string> = auth ? { Authorization: `Bearer ${auth}` } : { "X-Weir-Console": "1" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(url(path, query), {
    method,
    headers,
    credentials: auth ? "omit" : "same-origin",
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

// whoami is who the session in force belongs to.
export const whoami = () => api.get<Me>("/weir/v1/me");

// me checks a token and returns who it belongs to; every request after
// it carries the token.
export async function me(value: string): Promise<Me> {
  setToken(value);
  try {
    return await whoami();
  } catch (e) {
    setToken("");
    throw e;
  }
}

// --- shapes of weir's management API ---

export interface Member {
  ward_user_id?: string;
  // ward_deleted members cannot sign in, enabled or not: ward deleted their
  // user, as far as weir knows.
  ward_deleted?: boolean; // absent from an older weir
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
  // ward is who a ward token says the caller is.
  ward?: { issuer: string; user_id: string; roles?: string[]; organization_id?: string };
  // password says whether the member has a console password of their
  // own; absent where weir offers no password sign-in.
  password?: boolean;
}

// KeyOptions are what a key the caller makes for themselves may have: the
// routes on offer, and the default rates, zero for none.
export interface KeyOptions {
  models: string[];
  default_rpm: number;
  default_tpm: number;
}

export interface Application {
  id: string;
  max_concurrency?: number;
  name: string;
  disabled: boolean;
  allowed: string[];
  allowed_providers?: string[];
  ward_issuer?: string;
  ward_app_id?: string;
  // safety_policy is the ID of the content policy of its requests.
  safety_policy?: string;
  // durable_usage stores the usage of a request before its answer ends.
  durable_usage?: boolean;
  created_at: string;
}

export interface Project {
  id: string;
  name: string;
  description?: string;
  ward_organization_id?: string;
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
  // endpoints is missing where the address is the operator's to give.
  endpoints?: Record<string, string>;
  options?: string[];
  quota?: string;
  web_search?: Record<string, string>;
  // images are the image APIs the vendor documents.
  images?: string[];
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
  web_search?: string;
  safety_policy?: string;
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
  // image_tokens and output_images count image requests.
  image_tokens?: number;
  output_images?: number;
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
  image_input_tokens?: number;
  image_output_tokens?: number;
  output_images?: number;
  cost: string;
  // cost_status is missing from a weir older than it.
  cost_status?: "exact" | "estimated" | "unknown";
  // cost_may_be_low says that part of an estimate is unseen: left out, or
  // guessed, which may be too low or too high.
  cost_may_be_low?: boolean;
  ttft_ms?: number;
  duration_ms: number;
  unpriced?: boolean;
  // safety is what content policies found in the request and its answer.
  safety?: SafetyFinding[];
}

// SafetyFinding is a match of a content policy; it never holds the text.
export interface SafetyFinding {
  policy: string;
  rule: string;
  stage: "request" | "response";
  action: SafetyAction | "skipped";
  count: number;
}

export type SafetyAction = "log" | "mask" | "block";

export interface SafetyPolicy {
  id: string;
  name: string;
  description?: string;
  disabled: boolean;
  check_request: boolean;
  check_response: boolean;
  word_lists: { name: string; action: SafetyAction; words: string[]; allow?: string[]; whole_words?: boolean }[];
  detectors: Partial<Record<string, SafetyAction>>;
  moderation?: "log" | "block";
}

// Status is the configuration weir serves.
export interface Status {
  routes: number;
  problems: string[];
  budgets: boolean;
  mcp: boolean;
}

export interface MCPServer {
  id: string;
  name: string;
  description?: string;
  url: string;
  enabled: boolean;
  has_token: boolean;
  header_names?: string[];
  timeout_ms: number;
  max_result_bytes: number;
  rpm: number;
  log_arguments: boolean;
  created_at: string;
  updated_at: string;
}

export interface MCPTool {
  name: string;
  title?: string;
  description?: string;
  annotations: { title?: string; readOnlyHint?: boolean; destructiveHint?: boolean; idempotentHint?: boolean; openWorldHint?: boolean };
}

// MCPTools is what a server answered when weir last asked for its tools.
export interface MCPTools {
  tools: MCPTool[];
  skipped?: { name: string; reason: string }[];
  protocol_version?: string;
  read_at?: string;
  error?: string;
}

export interface MCPGrant {
  server_id: string;
  application_id: string;
  tools: string[];
  updated_at: string;
}

export const mcpOutcomes = ["ok", "tool_error", "unknown_tool", "invalid", "rate_limited", "content_blocked", "upstream_error", "timeout", "canceled", "error"] as const;

export interface MCPCall {
  id: string;
  created_at: string;
  application_id?: string;
  member_id?: string;
  key_id?: string;
  server?: string;
  tool: string;
  outcome: (typeof mcpOutcomes)[number];
  request_bytes: number;
  result_bytes: number;
  duration_ms: number;
  trace_id?: string;
  arguments?: unknown;
  safety?: SafetyFinding[];
}

export interface AuditEntry {
  id: string;
  created_at: string;
  actor_key_id?: string;
  actor_member_id?: string;
  action: string;
  resource: string;
  resource_id?: string;
  detail?: Record<string, unknown>;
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
