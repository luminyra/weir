// The console talks to the same weir that serves it. Paths resolve
// against the console's own URL, so a weir behind a path prefix works:
// /prefix/console/ calls /prefix/weir/v1/....
const root = new URL("../", window.location.href);

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

export type Mode = "team" | "personal";

export interface ConsoleConfig {
  mode: Mode;
  version: string;
}

let token = "";

export function setToken(value: string) {
  token = value;
}

export async function config(): Promise<ConsoleConfig> {
  const res = await fetch(new URL("console/config.json", root));
  if (!res.ok) throw new ApiError(res.status, res.statusText);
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
  const headers: Record<string, string> = { Authorization: `Bearer ${token}` };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(url(path, query), {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  if (!res.ok) throw new ApiError(res.status, errorMessage(text) || res.statusText);
  return (text ? JSON.parse(text) : undefined) as T;
}

// weir answers errors as problem details ({title, status, detail}); the
// personal control endpoints answer in plain text.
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

// --- shapes of weir's management API ---

export interface Member {
  id: string;
  name: string;
  role: "admin" | "member";
  disabled: boolean;
  email?: string;
  created_at: string;
}

export interface Key {
  id: string;
  name: string;
  member_id: string;
  application_id: string;
  project_id?: string;
  admin: boolean;
  allowed?: string[];
  rpm: number;
  tpm: number;
  expires_at?: string;
  revoked_at?: string;
  last_used_at?: string;
  created_at: string;
}

export interface Me {
  member: Member;
  key?: Key;
  application?: { id: string; name: string };
  ward?: unknown;
}

export interface Application {
  id: string;
  name: string;
  disabled: boolean;
  allowed: string[];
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
  disabled?: boolean;
  disabled_reason?: string;
  disabled_by?: string;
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
  disabled?: boolean;
  disabled_reason?: string;
  disabled_by?: string;
  no_probe?: boolean;
  quota?: unknown;
  rewrite?: unknown[];
  has_credential?: boolean;
}

export interface Preset {
  id: string;
  name: string;
  auth?: string;
  platform?: string;
  endpoints: Record<string, string>;
  options?: string[];
  quota?: string;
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
  requests: number;
  errors: number;
  input_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  output_tokens: number;
  cost: string;
}

export interface Summary {
  from: string;
  to: string;
  rows: UsageRow[];
  total_cost: string;
  total_requests: number;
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
  exhausted?: boolean;
  read_at?: string;
  error?: string;
}

export interface Alert {
  id: string;
  name: string;
  url: string;
  format: string;
  events?: string[];
  disabled?: boolean;
  has_secret?: boolean;
}


// A subscription account's allowance in personal mode. Percentages:
// used and remaining of limit 100.
export interface AccountQuota {
  account: string;
  plan?: string;
  windows?: (QuotaWindow & { model?: string; remaining: number; span?: number })[];
  read_at?: string;
  error?: string;
  unsupported?: boolean;
}
