import { tintAt, tintOf } from "@luminyra/console/lib/avatar";
import { queryOptions, useQuery } from "@tanstack/react-query";

import { type Alert, type Application, api, type Budget, enc, type Key, listAll, type MCPServer, type Member, type Model, type Preset, type PresetModel, type Project, type Provider, type Proxy, type Quota, type Route, type SafetyPolicy, type Status, type Summary, type TargetStatus, type UsageRecord } from "@/lib/api";
import { qk } from "@/lib/query-keys";

// The lists several pages share, read whole and cached under one key each
// (see query-keys.ts). A successful change invalidates the cache (see
// main.tsx and cache.ts), so a list is fresh after an edit.

export const providersQuery = queryOptions({
  queryKey: qk.providers(),
  queryFn: () => listAll<Provider>("/weir/v1/admin/providers", "providers"),
});

export const routesQuery = queryOptions({
  queryKey: qk.routes(),
  queryFn: () => listAll<Route>("/weir/v1/admin/routes", "routes"),
});

export const membersQuery = queryOptions({
  queryKey: qk.members(),
  queryFn: () => listAll<Member>("/weir/v1/admin/members", "members"),
});

export const appsQuery = queryOptions({
  queryKey: qk.apps(),
  queryFn: () => listAll<Application>("/weir/v1/admin/apps", "apps"),
});

export const projectsQuery = queryOptions({
  queryKey: qk.projects(),
  queryFn: () => listAll<Project>("/weir/v1/admin/projects", "projects"),
});

export const keysQuery = (member = "") =>
  queryOptions({
    queryKey: qk.keys(member),
    queryFn: () => listAll<Key>("/weir/v1/admin/keys", "keys", { member }),
  });

export const budgetsQuery = queryOptions({
  queryKey: qk.budgets(),
  queryFn: () => listAll<Budget>("/weir/v1/admin/budgets", "budgets"),
});

export const proxiesQuery = queryOptions({
  queryKey: qk.proxies(),
  queryFn: () => api.get<{ proxies: Proxy[] }>("/weir/v1/admin/proxies").then((r) => r.proxies ?? []),
});

export const alertsQuery = queryOptions({
  queryKey: qk.alerts(),
  queryFn: () => listAll<Alert>("/weir/v1/admin/alerts", "endpoints"),
});

export const policiesQuery = queryOptions({
  queryKey: qk.policies(),
  queryFn: () => listAll<SafetyPolicy>("/weir/v1/admin/safety-policies", "policies"),
});

// useAppTint is the tint of an application everywhere in the console: they
// take the tints in the order they were created, so that the first eight all
// differ and a new one changes none of the others.
export function useAppTint(id: string): string {
  const apps = useQuery(appsQuery).data ?? [];
  const place = [...apps].sort((a, b) => a.created_at.localeCompare(b.created_at) || a.id.localeCompare(b.id)).findIndex((a) => a.id === id);
  return place < 0 ? tintOf(id) : tintAt(place);
}

export const mcpServersQuery = queryOptions({
  queryKey: qk.mcpServers(),
  queryFn: () => listAll<MCPServer>("/weir/v1/admin/mcp-servers", "servers"),
});

// quotasQuery is what the providers' accounts have left, which weir asks them
// for and may take a while over.
export const quotasQuery = queryOptions({
  queryKey: qk.quota(),
  queryFn: () => api.get<{ quotas?: Quota[] }>("/weir/v1/admin/quota").then((r) => r.quotas ?? []),
});

export const statusQuery = queryOptions({
  queryKey: qk.status(),
  queryFn: () => api.get<Status>("/weir/v1/admin/status"),
});

export const modelsQuery = queryOptions({
  queryKey: qk.models(),
  queryFn: () => listAll<Model>("/weir/v1/admin/models", "models"),
});

export const presetsQuery = queryOptions({
  queryKey: qk.presets(),
  queryFn: () => api.get<{ presets: Preset[] }>("/weir/v1/admin/presets").then((r) => r.presets),
  staleTime: Infinity,
});

// The built-in models of the provider presets, with their prices and the
// routes that use them.
export const presetModelsQuery = queryOptions({
  queryKey: qk.presetModels(),
  queryFn: () => api.get<{ models: PresetModel[] }>("/weir/v1/admin/presets/models").then((r) => r.models ?? []),
});

// usageQuery is an admin usage summary, cached by its query.
export const usageQuery = (query: Record<string, string>) =>
  queryOptions({
    queryKey: qk.usage("/weir/v1/admin/usage", query),
    queryFn: () => api.get<Summary>("/weir/v1/admin/usage", query),
  });

// sampleSize is how many of the latest requests the insight charts read:
// two pages of the usage log.
export const sampleSize = 1000;

// usageSampleQuery reads the latest requests of a usage log path, two
// pages of 500, for the charts that need each request rather than sums:
// the hours of the week, durations, failures. scope narrows it, as the
// usage page's member or application.
export const usageSampleQuery = (path: string, scope: Record<string, string> = {}) =>
  queryOptions({
    queryKey: qk.usageSample(path, JSON.stringify(scope)),
    queryFn: async () => {
      const out: UsageRecord[] = [];
      let after = "";
      for (let i = 0; i < sampleSize / 500; i++) {
        const page = await api.get<{ requests?: UsageRecord[]; next?: string }>(path, { ...scope, limit: 500, after: after || undefined });
        out.push(...(page.requests ?? []));
        if (!page.next) break;
        after = page.next;
      }
      return out;
    },
    staleTime: 60_000,
  });

export const routeQuery = (name: string) =>
  queryOptions({
    queryKey: qk.route(name),
    queryFn: () => api.get<Route>(`/weir/v1/admin/routes/${enc(name)}`),
  });

// RouteStatus is how a route's targets stand now and how many requests
// wait in its queue.
export interface RouteStatus {
  status: TargetStatus[];
  queued?: number;
  queue_limit?: number;
}

// routeStatusQuery is a route's live status; the route page and the
// capacity page share it, so it has one shape.
export const routeStatusQuery = (name: string) =>
  queryOptions({
    queryKey: qk.routeStatus(name),
    queryFn: () => api.get<RouteStatus>(`/weir/v1/admin/routes/${enc(name)}/status`).then((r) => ({ ...r, status: r.status ?? [] })),
  });
