// qk names every query the console caches. Each key starts with its own
// first segment and holds one shape of data, so two pages reading the
// same key always agree on what is under it; mutations invalidate by
// these prefixes (see cache.ts).
export const qk = {
  config: () => ["config"] as const,
  signIn: () => ["sign-in"] as const,
  wardCallback: () => ["ward-callback"] as const,
  me: (token: string) => ["me", token] as const,

  providers: () => ["providers"] as const,
  provider: (name: string) => ["provider", name] as const,
  providerQuota: (name: string) => ["provider-quota", name] as const,
  routes: () => ["routes"] as const,
  route: (name: string) => ["route", name] as const,
  // routeStatus is a route's {status, queued, queue_limit}.
  routeStatus: (name: string) => ["route-status", name] as const,
  members: () => ["members"] as const,
  apps: () => ["apps"] as const,
  projects: () => ["projects"] as const,
  keys: (member = "") => ["keys", member] as const,
  budgets: () => ["budgets"] as const,
  budgetSubjects: () => ["budget-subjects"] as const,
  alerts: () => ["alerts"] as const,
  policies: () => ["safety-policies"] as const,
  mcpServers: () => ["mcp-servers"] as const,
  mcpTools: (id: string) => ["mcp-tools", id] as const,
  mcpGrants: (id: string) => ["mcp-grants", id] as const,
  mcpCalls: (...scope: string[]) => ["mcp-calls", ...scope] as const,
  proxies: () => ["proxies"] as const,
  models: () => ["models"] as const,
  modelsUnpriced: () => ["models-unpriced"] as const,
  presets: () => ["presets"] as const,
  presetModels: () => ["preset-models"] as const,
  catalog: () => ["catalog"] as const,
  catalogModel: (name: string) => ["catalog-model", name] as const,
  usage: (path: string, query: Record<string, string | undefined>) => ["usage", path, query] as const,
  usageRecent: (...scope: string[]) => ["usage-recent", ...scope] as const,
  usageSample: (path: string, scope: string) => ["usage-sample", path, scope] as const,
  routingRecent: (route: string) => ["routing-recent", route] as const,
  capacity: () => ["capacity"] as const,
  status: () => ["status"] as const,
  quota: () => ["quota"] as const,
  audit: (query: Record<string, string | undefined>) => ["audit", query] as const,
  meKeys: () => ["me-keys"] as const,
  meKeyOptions: () => ["me-key-options"] as const,
  meOrganizations: () => ["me-organizations"] as const,
  meBudgets: () => ["me-budgets"] as const,
};

export type QueryKeyName = keyof typeof qk;
