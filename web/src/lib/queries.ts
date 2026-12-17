import { queryOptions } from "@tanstack/react-query";

import { type Alert, type Application, api, type Budget, type Key, listAll, type Member, type Model, type Preset, type PresetModel, type Project, type Provider, type Route, type Summary } from "@/lib/api";

// The lists several pages share, read whole and cached under one key each.
// Every successful change invalidates the cache (see main.tsx), so a list
// is fresh after any edit.

export const providersQuery = queryOptions({
  queryKey: ["providers"],
  queryFn: () => listAll<Provider>("/weir/v1/admin/providers", "providers"),
});

export const routesQuery = queryOptions({
  queryKey: ["routes"],
  queryFn: () => listAll<Route>("/weir/v1/admin/routes", "routes"),
});

export const membersQuery = queryOptions({
  queryKey: ["members"],
  queryFn: () => listAll<Member>("/weir/v1/admin/members", "members"),
});

export const appsQuery = queryOptions({
  queryKey: ["apps"],
  queryFn: () => listAll<Application>("/weir/v1/admin/apps", "apps"),
});

export const projectsQuery = queryOptions({
  queryKey: ["projects"],
  queryFn: () => listAll<Project>("/weir/v1/admin/projects", "projects"),
});

export const keysQuery = (member = "") =>
  queryOptions({
    queryKey: ["keys", member],
    queryFn: () => listAll<Key>("/weir/v1/admin/keys", "keys", { member }),
  });

export const budgetsQuery = queryOptions({
  queryKey: ["budgets"],
  queryFn: () => listAll<Budget>("/weir/v1/admin/budgets", "budgets"),
});

export const alertsQuery = queryOptions({
  queryKey: ["alerts"],
  queryFn: () => listAll<Alert>("/weir/v1/admin/alerts", "endpoints"),
});

export const modelsQuery = queryOptions({
  queryKey: ["models"],
  queryFn: () => listAll<Model>("/weir/v1/admin/models", "models"),
});

export const presetsQuery = queryOptions({
  queryKey: ["presets"],
  queryFn: () => api.get<{ presets: Preset[] }>("/weir/v1/admin/presets").then((r) => r.presets),
  staleTime: Infinity,
});

// The built-in models of the provider presets, with their prices and the
// routes that use them.
export const presetModelsQuery = queryOptions({
  queryKey: ["preset-models"],
  queryFn: () => api.get<{ models: PresetModel[] }>("/weir/v1/admin/presets/models").then((r) => r.models ?? []),
});

// usageQuery is an admin usage summary, cached by its query.
export const usageQuery = (query: Record<string, string>) =>
  queryOptions({
    queryKey: ["usage", "/weir/v1/admin/usage", query],
    queryFn: () => api.get<Summary>("/weir/v1/admin/usage", query),
  });
