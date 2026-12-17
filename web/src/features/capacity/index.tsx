import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Cable, Hourglass, RefreshCw, Split } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { BarList, type Share } from "@/components/charts/bar-list";
import { color } from "@/components/charts/colors";
import { ComboboxDropdown } from "@/components/combobox-dropdown";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { PageHeader } from "@/components/page-header";
import { StatCard } from "@/components/stat-card";
import { Hint, When } from "@/components/when";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Meter, MeterLabel } from "@/components/ui/meter";
import { api, type CredentialCapacity, enc, type TargetStatus, type UsageRecord } from "@/lib/api";
import { percent, relative, time, when } from "@/lib/format";
import { routesQuery } from "@/lib/queries";
import { useReason } from "@/lib/reasons";

// Capacity refreshes this often while open.
const refresh = 15_000;

// Capacity shows how full the upstreams are, how a route's targets stand
// and why requests waited, retried or skipped a target in the past hour.
export function Capacity() {
  const { t } = useTranslation();
  const reason = useReason();
  const [route, setRoute] = useState("");
  const routes = useQuery(routesQuery);
  const capacity = useQuery({ queryKey: ["capacity"], queryFn: () => api.get<{ credentials: CredentialCapacity[]; as_of: string }>("/weir/v1/admin/capacity"), refetchInterval: refresh });
  const targets = useQuery({
    queryKey: ["route-status", route],
    enabled: !!route,
    queryFn: () => api.get<{ status: TargetStatus[]; queued?: number; queue_limit?: number }>(`/weir/v1/admin/routes/${enc(route)}/status`),
    refetchInterval: refresh,
  });
  const activity = useQuery({ queryKey: ["routing-recent", route], queryFn: () => api.get<{ requests: UsageRecord[] }>("/weir/v1/admin/routing/recent", { route }).then((r) => r.requests ?? []), refetchInterval: refresh });
  const refreshing = capacity.isFetching || targets.isFetching || activity.isFetching;

  const cap = columns<CredentialCapacity>();
  const capacityColumns = cap.columns([
    cap.accessor("provider", {
      header: t("capacity.upstream"),
      cell: ({ getValue }) => (
        <Link to="/providers/$name" params={{ name: getValue() }} className="font-medium text-link hover:underline">
          {getValue()}
        </Link>
      ),
    }),
    cap.accessor((c) => c.credential ?? "", { id: "credential", header: t("common.credential"), cell: ({ getValue }) => <span className="whitespace-nowrap">{getValue() || "—"}</span> }),
    cap.display({
      id: "inFlight",
      header: t("capacity.inFlightLimit"),
      cell: ({ row: { original: c } }) =>
        c.in_flight === undefined ? (
          <span className="text-muted-foreground">{t("capacity.untracked")}</span>
        ) : (
          <Meter value={c.in_flight} max={c.max_concurrency}>
            <MeterLabel>
              {c.in_flight} / {c.max_concurrency}
            </MeterLabel>
          </Meter>
        ),
    }),
    cap.display({
      id: "state",
      header: t("common.state"),
      cell: ({ row: { original: c } }) =>
        c.disabled ? (
          <Badge variant="destructive">{t("common.off")}</Badge>
        ) : c.in_flight === undefined ? (
          <Badge variant="secondary">{t("capacity.noCap")}</Badge>
        ) : c.in_flight >= c.max_concurrency ? (
          <Badge variant="warning">{t("capacity.full")}</Badge>
        ) : (
          <Badge variant="success">{t("capacity.hasRoom")}</Badge>
        ),
    }),
  ]);

  const tcol = columns<TargetStatus>();
  const targetColumns = tcol.columns([
    tcol.display({ id: "upstream", header: t("capacity.upstream"), cell: ({ row: { original: r } }) => [r.provider, r.credential].filter(Boolean).join(" / ") }),
    tcol.display({ id: "model", header: t("common.model"), cell: ({ row: { original: r } }) => <code className="font-mono text-[13px]">{r.model}</code> }),
    tcol.display({
      id: "status",
      header: t("capacity.routingStatus"),
      cell: ({ row: { original: r } }) => (r.available ? <Badge variant="success">{t("capacity.eligible")}</Badge> : <Badge variant="warning">{r.unavailable_reason ? reason(r.unavailable_reason) : t("capacity.unavailable")}</Badge>),
    }),
    tcol.display({
      id: "until",
      header: t("capacity.waitUntil"),
      cell: ({ row: { original: r } }) =>
        r.cooling_until ? (
          <Hint content={time(r.cooling_until)}>
            <span className="text-muted-foreground">{relative(r.cooling_until)}</span>
          </Hint>
        ) : (
          "—"
        ),
    }),
  ]);

  const acol = columns<UsageRecord>();
  const activityColumns = acol.columns([
    acol.display({ id: "time", header: t("common.time"), cell: ({ row }) => <When value={row.original.created_at} /> }),
    acol.display({ id: "route", header: t("common.route"), cell: ({ row }) => <code className="font-mono text-[13px]">{row.original.route || "—"}</code> }),
    acol.display({
      id: "status",
      header: t("common.status"),
      cell: ({ row: { original: r } }) => (
        <Badge variant={r.status >= 400 ? "destructive" : "success"}>
          {r.status} {r.error_kind && reason(r.error_kind)}
        </Badge>
      ),
    }),
    acol.display({
      id: "events",
      header: t("capacity.skippedOrRetried"),
      cell: ({ row: { original: r } }) =>
        r.routing_events?.length ? (
          <ol className="grid min-w-96 gap-1.5">
            {r.routing_events.map((e, i) => (
              <li key={i} className="flex flex-wrap items-center gap-x-2 gap-y-1">
                <Badge variant="secondary">{t(`capacity.actions.${e.action}`)}</Badge>
                <span>{[e.provider, e.credential].filter(Boolean).join(" / ")}</span>
                <code className="font-mono text-[13px]">{e.model}</code>
                <span className="text-muted-foreground">
                  {reason(e.reason)}
                  {e.status ? ` · ${e.status}` : ""}
                  {e.wait_ms ? ` · ${e.wait_ms} ms` : ""}
                </span>
              </li>
            ))}
          </ol>
        ) : (
          <span className="text-muted-foreground">{r.attempts > 1 ? t("capacity.attempts", { count: r.attempts }) : "—"}</span>
        ),
    }),
    acol.display({ id: "last", header: t("capacity.lastUpstream"), cell: ({ row: { original: r } }) => [r.provider, r.credential].filter(Boolean).join(" / ") || "—" }),
  ]);

  const tracked = (capacity.data?.credentials ?? []).filter((c) => c.in_flight !== undefined && !c.disabled);
  const inFlight = tracked.reduce((n, c) => n + (c.in_flight ?? 0), 0);
  const limit = tracked.reduce((n, c) => n + c.max_concurrency, 0);
  const full = tracked.filter((c) => (c.in_flight ?? 0) >= c.max_concurrency).length;
  const events = (activity.data ?? []).flatMap((r) => r.routing_events ?? []);
  const reasons = [...events.reduce((m, e) => m.set(e.reason, (m.get(e.reason) ?? 0) + 1), new Map<string, number>()).entries()].sort((a, b) => b[1] - a[1]);
  const shares: Share[] = reasons.slice(0, 5).map(([k, n], i) => ({ key: k, label: reason(k), value: n, color: color(i) }));
  if (reasons.length > 5) shares.push({ key: "other", label: t("common.other"), value: reasons.slice(5).reduce((n, [, v]) => n + v, 0), color: color(-1) });
  const queue = targets.data?.queue_limit ? targets.data : undefined;

  return (
    <>
      <PageHeader
        title={t("nav.pages.capacity")}
        description={t("capacity.description")}
        actions={
          <Button variant="outline" disabled={refreshing} onClick={() => void Promise.all([capacity.refetch(), routes.refetch(), activity.refetch(), route && targets.refetch()])}>
            <RefreshCw className={refreshing ? "animate-spin" : undefined} />
            {t("common.refresh")}
          </Button>
        }
      />
      <ErrorAlert error={capacity.error ?? routes.error ?? targets.error ?? activity.error} className="mb-4" />
      <div className="mb-4 grid grid-cols-2 gap-3 lg:grid-cols-4">
        <StatCard icon={Cable} loading={capacity.isPending} label={t("capacity.inFlight")} value={limit ? `${inFlight} / ${limit}` : "—"} sub={limit ? t("capacity.ofCapped", { share: percent(inFlight, limit) }) : t("capacity.noCapped")} />
        <StatCard icon={Hourglass} loading={capacity.isPending} label={t("capacity.fullCredentials")} value={tracked.length ? `${full} / ${tracked.length}` : "—"} />
        <StatCard icon={Split} loading={activity.isPending} label={t("capacity.routingEvents")} value={events.length} sub={t("capacity.pastHour")} />
        <StatCard icon={RefreshCw} label={t("capacity.asOf")} value={capacity.data?.as_of ? when(capacity.data.as_of) : "—"} sub={t("capacity.refreshes")} />
      </div>
      <div className="flex flex-col gap-4">
        <Card className="pb-0">
          <CardHeader>
            <CardTitle>{t("capacity.upstreamCapacity")}</CardTitle>
            <CardDescription>{t("capacity.upstreamNote")}</CardDescription>
          </CardHeader>
          <div className="border-t">
            <DataTable columns={capacityColumns} rowId={(c) => c.credential_id ?? c.provider_id} data={capacity.data?.credentials} loading={capacity.isPending} empty={t("capacity.noLimits")} />
          </div>
        </Card>
        <ComboboxDropdown className="max-w-sm" aria-label={t("capacity.filterRoute")} placeholder={t("routes.all")} value={route} onChange={setRoute} items={(routes.data ?? []).map((r) => ({ value: r.name, label: r.name }))} />
        {route && (
          <Card className="pb-0">
            <CardHeader>
              <CardTitle>{t("capacity.targetStatus")}</CardTitle>
              {queue && <CardDescription>{t("capacity.queue", { queued: queue.queued ?? 0, limit: queue.queue_limit })}</CardDescription>}
            </CardHeader>
            <div className="border-t">
              <DataTable key={route} columns={targetColumns} rowId={(r) => [r.provider, r.model, r.credential, ...(r.via ?? [])].join("/")} data={targets.data?.status} loading={targets.isPending} empty={t("capacity.noTargets")} />
            </div>
          </Card>
        )}
        {shares.length > 0 && (
          <Card>
            <CardHeader>
              <CardTitle>{t("capacity.whyPassedOver")}</CardTitle>
            </CardHeader>
            <CardContent>
              <BarList items={shares} format={(v) => String(v)} />
            </CardContent>
          </Card>
        )}
        <Card className="pb-0">
          <CardHeader>
            <CardTitle>{t("capacity.recentActivity")}</CardTitle>
            <CardDescription>{t("capacity.recentNote")}</CardDescription>
          </CardHeader>
          <div className="border-t">
            <DataTable key={route} columns={activityColumns} rowId={(r) => r.id} data={activity.data} loading={activity.isPending} empty={t("capacity.noEvents")} />
          </div>
        </Card>
      </div>
    </>
  );
}
