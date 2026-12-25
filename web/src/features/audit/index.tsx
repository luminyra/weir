import { ComboboxDropdown } from "@luminyra/console/combobox-dropdown";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { FilterField, Filters, PickFilter, RangeFilter } from "@luminyra/console/filters";
import { columns } from "@luminyra/console/lib/table";
import { useFilters } from "@luminyra/console/lib/use-filters";
import { PageHeader } from "@luminyra/console/page-header";
import { Badge } from "@luminyra/console/ui/badge";
import { Card } from "@luminyra/console/ui/card";
import { Clip, When } from "@luminyra/console/when";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { useId } from "react";
import { useTranslation } from "react-i18next";

import { useLabel } from "@/hooks/use-label";
import { api, type AuditEntry, type Page } from "@/lib/api";
import { actions, changes, resources } from "@/lib/audit";
import { span } from "@/lib/days";
import { appsQuery, membersQuery, projectsQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";

const route = getRouteApi("/admin/audit");

// Audit pages through the changes made through the admin API, newest first,
// all of them or those that the filters pick.
export function Audit() {
  const { t } = useTranslation();
  const label = useLabel();
  const search = route.useSearch();
  const { set, put, clear, active, key } = useFilters(search);
  const members = useQuery(membersQuery);
  const query = { actor: search.actor, action: search.action, resource: search.resource, ...span(search.from, search.to) };
  const log = useInfiniteQuery({
    queryKey: qk.audit(query),
    queryFn: ({ pageParam }) => api.get<Page & { entries?: AuditEntry[] }>("/weir/v1/admin/audit", { ...query, limit: 50, after: pageParam }),
    initialPageParam: "",
    getNextPageParam: (page) => page.next || undefined,
  });
  const who = (e: AuditEntry) => members.data?.find((m) => m.id === e.actor_member_id)?.name ?? (e.actor_key_id || e.actor_member_id || "weir");
  const col = columns<AuditEntry>();
  const cols = col.columns([
    col.display({ id: "time", header: t("common.time"), cell: ({ row }) => <When value={row.original.created_at} /> }),
    col.display({ id: "actor", header: t("audit.actor"), cell: ({ row }) => <Clip max="max-w-48">{who(row.original)}</Clip> }),
    col.display({ id: "action", header: t("audit.action"), cell: ({ row: { original: e } }) => <Badge variant={e.action === "delete" ? "destructive" : "outline"}>{label("audit.actions", e.action)}</Badge> }),
    col.display({
      id: "resource",
      header: t("audit.resource"),
      cell: ({ row: { original: e } }) => (
        <span>
          {label("audit.resources", e.resource)} <code className="font-mono text-xs [overflow-wrap:anywhere] text-muted-foreground">{e.resource_id ?? ""}</code>
        </span>
      ),
    }),
    col.display({ id: "detail", header: t("audit.detail"), meta: { className: "max-w-md", wide: true }, cell: ({ row }) => <Detail entry={row.original} /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.audit")} description={t("audit.description")} />
      <Card className="gap-0 py-0">
        <Filters active={active} onClear={clear}>
          <ActorFilter value={search.actor} onChange={set("actor")} />
          <PickFilter label={t("audit.action")} value={search.action} items={actions.map((a) => ({ value: a, label: label("audit.actions", a) }))} onChange={set("action")} />
          <PickFilter label={t("audit.resource")} value={search.resource} items={resources.map((r) => ({ value: r, label: label("audit.resources", r) }))} onChange={set("resource")} />
          <RangeFilter label={t("filters.dates")} from={search.from} to={search.to} onChange={(from, to) => put({ from, to })} />
        </Filters>
        <DataTable
          error={log.error}
          key={key}
          columns={cols}
          rowId={(e) => e.id}
          loading={log.isPending}
          empty={active ? t("common.noMatches") : t("audit.empty")}
          pageSize={50}
          cursor={{ pages: log.data?.pages.map((p) => p.entries ?? []) ?? [], hasMore: log.hasNextPage, loading: log.isFetchingNextPage, load: log.fetchNextPage }}
        />
      </Card>
    </>
  );
}

// ActorFilter picks a member, found by typing as there may be many. One who
// was deleted shows as the ID that the address has.
function ActorFilter({ value, onChange }: { value: string | undefined; onChange: (value: string | undefined) => void }) {
  const { t } = useTranslation();
  const id = useId();
  const items = (useQuery(membersQuery).data ?? []).map((m) => ({ value: m.id, label: m.name }));
  if (value && !items.some((o) => o.value === value)) items.push({ value, label: value });
  return (
    <FilterField id={id} label={t("audit.actor")}>
      <ComboboxDropdown id={id} className="h-8 sm:w-44" placeholder={t("filters.anyOf", { name: t("audit.actor") })} items={items} value={value ?? ""} onChange={(v) => onChange(v || undefined)} />
    </FilterField>
  );
}

// Detail says what an entry changed, a field and its value after another, with
// the JSON that the log has beneath.
function Detail({ entry: { action, detail } }: { entry: AuditEntry }) {
  const { t } = useTranslation();
  const label = useLabel();
  const names = useNames();
  if (!detail || Object.keys(detail).length === 0) return "—";
  const { set, values } = changes(action, detail);
  const write = (v: unknown): string => {
    if (typeof v === "boolean") return t(v ? "audit.yes" : "audit.no");
    if (Array.isArray(v)) return v.map(write).join(t("overview.and")) || t("common.none");
    if (v && typeof v === "object") return Object.entries(v).map(([k, x]) => `${label("audit.fields", k)} ${write(x)}`).join(" ") || t("common.none");
    if (v === "*") return t("common.everything");
    return names.get(String(v)) ?? String(v);
  };
  return (
    <div className="flex min-w-0 flex-col gap-1 text-[13px]">
      <dl className="flex flex-wrap gap-x-3 gap-y-0.5 [overflow-wrap:anywhere] whitespace-normal">
        {values.map(([k, v]) => (
          <Pair key={k} name={label("audit.fields", k)}>{write(v)}</Pair>
        ))}
        {set.length > 0 && <Pair name={t("audit.changed")}>{set.map((k) => label("audit.fields", k)).join(t("overview.and"))}</Pair>}
      </dl>
      <details className="w-full text-xs">
        <summary className="w-fit cursor-pointer rounded-sm text-muted-foreground outline-ring hover:text-foreground focus-visible:outline-2">{t("audit.raw")}</summary>
        <pre className="mt-1 rounded-md bg-muted px-2.5 py-2 font-mono [overflow-wrap:anywhere] whitespace-pre-wrap">{JSON.stringify(detail, null, 2)}</pre>
      </details>
    </div>
  );
}

function Pair({ name, children }: { name: string; children: string }) {
  return (
    <div className="flex min-w-0 gap-1.5">
      <dt className="shrink-0 text-muted-foreground">{name}</dt>
      <dd className="min-w-0">{children}</dd>
    </div>
  );
}

// useNames has the names of the members, applications and projects that a
// detail knows by their IDs.
function useNames(): Map<string, string> {
  const lists = [useQuery(membersQuery).data, useQuery(appsQuery).data, useQuery(projectsQuery).data];
  return new Map(lists.flatMap((list) => (list ?? []).map((x) => [x.id, x.name] as const)));
}
