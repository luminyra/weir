import { AppMark } from "@luminyra/console/app-mark";
import { BarList } from "@luminyra/console/charts/bar-list";
import { Metric } from "@luminyra/console/charts/metric";
import { Sparkline } from "@luminyra/console/charts/sparkline";
import { type StatePart, StateBar } from "@luminyra/console/charts/state-bar";
import { DataTableColumnHeader } from "@luminyra/console/data-table/column-header";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FlowEmpty } from "@luminyra/console/flow-empty";
import { columns } from "@luminyra/console/lib/table";
import { useMediaQuery } from "@luminyra/console/lib/use-media-query";
import { moreLink, overviewColumns, Picture } from "@luminyra/console/overview";
import { MemberAvatar } from "@luminyra/console/member-avatar";
import { PageHeader } from "@luminyra/console/page-header";
import { Figures, Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { Activity, CircleDollarSign, Plus, Timer, TriangleAlert } from "lucide-react";
import { lazy, Suspense, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { ModelMark } from "@/components/brand";
import { RangeSelect } from "@/components/range-select";
import { RouteMark } from "@/components/route-mark";
import { useAppMark } from "@/lib/app-mark";
import { buildFlow } from "@/lib/flow";
import { count, dayAfter, days, millis, money, percent, shortDay, utcDay } from "@/lib/format";
import { stateOf } from "@/lib/provider-state";
import { appsQuery, providersQuery, routesQuery, usageQuery } from "@/lib/queries";
import { fallback, fromOf } from "@/lib/range";
import { before, byGroup, slots, sums } from "@/lib/series";

import type { DailyMeasure } from "./daily";
import { FlowView } from "./flow-view";
import { GettingStarted } from "./getting-started";
import { Pending } from "./todos";

const Daily = lazy(() => import("./daily").then((m) => ({ default: m.Daily })));

const page = getRouteApi("/admin/");

interface Span {
  from: string;
  to: string;
}

const rangeOf = ({ from, to }: Span) => ({ from, to: dayAfter(to) });

// Overview answers, for the range at its top: how much is asked, what it
// costs, how much fails and how long it takes, each beside the range before;
// where the requests went and how that changed by the day; then what needs
// doing, who spends the most and how the providers stand. Every block reads
// for itself, so that one that is slow or cannot be read leaves the others
// standing.
export function Overview() {
  const { t } = useTranslation();
  const search = page.useSearch();
  const span: Span = { from: search.from ?? fromOf(fallback), to: search.to ?? utcDay(0) };
  const byDay = useQuery(usageQuery({ ...rangeOf(span), by: "day" }));
  const providers = useQuery(providersQuery);
  // What needs doing stands beside the flow, or before it where there is no
  // room for that.
  const wide = useMediaQuery("(min-width: 80rem)");
  // A provider has one color on this page, by its place in the list.
  const slot = useMemo(() => slots((providers.data ?? []).map((p) => p.name)), [providers.data]);
  return (
    <>
      <PageHeader title={t("nav.pages.overview")} description={t("overview.range", { from: shortDay(span.from), to: shortDay(span.to) })} actions={<RangeSelect />} />
      <ErrorAlert error={byDay.error} className="mb-5" />
      <GettingStarted requests={byDay.data?.total_requests} />
      <Headline span={span} />
      <div className={overviewColumns}>
        <div>
          {!wide && <Pending />}
          <Traffic span={span} slot={slot} />
          <PerDay span={span} slot={slot} />
          <BusiestRoutes span={span} />
        </div>
        <div>
          {wide && <Pending />}
          <Spenders span={span} />
          <Gateway />
        </div>
      </div>
    </>
  );
}

// Headline is the range in four figures, each with its trend and how it
// compares with as many days before.
function Headline({ span: { from, to } }: { span: Span }) {
  const { t } = useTranslation();
  const past = before(from, to);
  const now = useQuery(usageQuery({ ...rangeOf({ from, to }), by: "day" }));
  const then = useQuery(usageQuery({ ...rangeOf(past), by: "day" }));
  if (now.error) return null;
  const at = new Map((now.data?.rows ?? []).map((r) => [r.group, r]));
  const xs = days(from, to);
  const a = sums(now.data?.rows ?? []);
  // A range without requests is nothing to compare with.
  const b = then.data?.total_requests ? sums(then.data.rows) : undefined;
  const loading = now.isPending;
  const trend = (value: (x: string) => number, format: (v: number, x: string) => string) => a.requests ? ({ values: xs.map(value), label: (i: number) => t("overview.dayValue", { day: shortDay(xs[i]), value: format(value(xs[i]), xs[i]) }) }) : undefined;
  const share = (errors: number, requests: number) => (requests ? errors / requests : 0);
  const change = (now: number, before: number | undefined, good: "up" | "down" | "none", points?: boolean) => (a.requests ? { now, before, good, days: past.days, points } : undefined);
  return (
    <Figures className="mb-5">
      <Metric icon={Activity} label={t("common.requests")} loading={loading} value={count(a.requests)} change={change(a.requests, b?.requests, "none")} trend={trend((x) => at.get(x)?.requests ?? 0, count)} />
      <Metric icon={CircleDollarSign} label={t("common.cost")} loading={loading} value={money(a.cost)} change={change(a.cost, b?.cost, "none")} trend={trend((x) => Number(at.get(x)?.cost ?? 0), money)} />
      <Metric
        icon={TriangleAlert}
        label={t("overview.failedFigure")}
        loading={loading}
        tone={share(a.errors, a.requests) >= 0.05 ? "alert" : undefined}
        value={percent(a.errors, a.requests)}
        change={change(share(a.errors, a.requests), b && share(b.errors, b.requests), "down", true)}
        trend={trend(
          (x) => share(at.get(x)?.errors ?? 0, at.get(x)?.requests ?? 0),
          (_, x) => percent(at.get(x)?.errors ?? 0, at.get(x)?.requests ?? 0),
        )}
      />
      <Metric icon={Timer} label={t("overview.medianDuration")} loading={loading} value={a.median ? millis(Math.round(a.median)) : "—"} change={a.median ? change(a.median, b?.median, "down") : undefined} trend={trend((x) => at.get(x)?.duration_p50_ms ?? 0, millis)} />
    </Figures>
  );
}

// Traffic is where the range's requests went.
function Traffic({ span, slot }: { span: Span; slot: Map<string, number> }) {
  const { t } = useTranslation();
  const appRoute = useQuery(usageQuery({ ...rangeOf(span), by: "application", split: "route" }));
  const routeProvider = useQuery(usageQuery({ ...rangeOf(span), by: "route", split: "provider" }));
  // Names and states come as they may: ids and "on" stand in for them.
  const providers = useQuery(providersQuery);
  const apps = useQuery(appsQuery);
  const routes = useQuery(routesQuery);
  const flow = useMemo(() => {
    if (!appRoute.data || !routeProvider.data) return undefined;
    const appNames = new Map((apps.data ?? []).map((a) => [a.id, a.name]));
    const state = new Map((providers.data ?? []).map((p) => [p.name, stateOf(p)]));
    return buildFlow(
      appRoute.data.rows,
      routeProvider.data.rows,
      {
        application: (id) => appNames.get(id) ?? (id ? id.slice(0, 8) : t("overview.flow.noApplication")),
        route: (r) => r || t("overview.unrouted"),
        provider: (p) => p || t("overview.flow.unserved"),
        other: t("common.other"),
      },
      (p) => state.get(p) ?? "ok",
    );
  }, [appRoute.data, routeProvider.data, apps.data, providers.data, t]);
  const error = appRoute.error ?? routeProvider.error;
  const next = !providers.data?.length ? "provider" : !routes.data?.length ? "route" : "key";
  return (
    <Section flush title={t("overview.flow.title")} description={t("overview.flow.note")}>
      <ErrorAlert error={error} className="m-4 w-auto sm:m-5" />
      {!flow ? (
        !error && <Skeleton className="m-4 h-72 sm:m-5" />
      ) : flow.total === 0 ? (
        <FlowEmpty
          columns={[
            { title: t("overview.flow.applications"), kind: "application" },
            { title: t("overview.flow.routes"), kind: "route" },
            { title: t("overview.flow.providers"), kind: "provider" },
          ]}
          action={
            <Button size="sm" nativeButton={false} render={next === "provider" ? <Link to="/providers" search={{ create: 1 }} /> : next === "route" ? <Link to="/routes" /> : <Link to="/keys" />}>
              <Plus />
              {t(`overview.flow.next.${next}`)}
            </Button>
          }
        >
          {t(`overview.flow.empty.${next}`)}
        </FlowEmpty>
      ) : (
        <FlowView flow={flow} slot={slot} range={span} />
      )}
    </Section>
  );
}

// PerDay is the same traffic day by day.
function PerDay({ span, slot }: { span: Span; slot: Map<string, number> }) {
  const { t } = useTranslation();
  const [measure, setMeasure] = useState<DailyMeasure>("requests");
  const q = useQuery(usageQuery({ ...rangeOf(span), by: "day", split: "provider" }));
  if (q.data?.total_requests === 0) return null;
  return (
    <Section
      title={t("overview.perDay")}
      description={t("overview.perDayNote")}
      action={
        <Segmented
          label={t("overview.measure")}
          value={measure}
          onChange={setMeasure}
          items={[
            { value: "requests", label: t("common.requests") },
            { value: "cost", label: t("common.cost") },
            { value: "errors", label: t("overview.failedSeries") },
          ]}
        />
      }
    >
      <ErrorAlert error={q.error} />
      {q.data ? (
        <Suspense fallback={<Skeleton className="h-65 w-full" />}>
          <Daily rows={q.data.rows} {...span} measure={measure} slot={slot} />
        </Suspense>
      ) : (
        !q.error && <Skeleton className="h-65 w-full" />
      )}
    </Section>
  );
}

const spenders = ["application", "member", "model"] as const;

// Spenders are who and what the money went to, five of each at most.
function Spenders({ span }: { span: Span }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [by, setBy] = useState<(typeof spenders)[number]>("application");
  const q = useQuery(usageQuery({ ...rangeOf(span), by }));
  const apps = useQuery(appsQuery);
  const { mark } = useAppMark();
  const rows = (q.data?.rows ?? []).filter((r) => Number(r.cost) > 0).sort((a, b) => Number(b.cost) - Number(a.cost));
  return (
    <Section
      title={t("overview.spenders")}
      action={
        <Link to="/usage" search={{ ...span, by }} className={moreLink}>
          {t("overview.allSpenders")}
        </Link>
      }
    >
      <Segmented label={t("overview.spendersBy")} value={by} onChange={setBy} items={spenders.map((k) => ({ value: k, label: t(`common.${k}`) }))} className="w-full [&>button]:flex-auto" />
      <ErrorAlert error={q.error} />
      {q.isPending ? (
        <Skeleton className="h-40 w-full" />
      ) : rows.length === 0 ? (
        !q.error && <p className="text-sm text-muted-foreground">{t("overview.noSpend")}</p>
      ) : (
        <BarList
          label={t("overview.spenders")}
          format={money}
          total={Number(q.data!.total_cost)}
          items={rows.slice(0, 5).map((r) => {
            const name = r.name || (by === "application" && apps.data?.find((a) => a.id === r.group)?.name) || r.group || t("overview.flow.noApplication");
            return {
              key: r.group,
              name,
              label: name,
              icon: by === "application" ? <AppMark {...mark({ id: r.group, name })} size="sm" beside /> : by === "model" ? <ModelMark model={r.group} size="xs" tile /> : <MemberAvatar name={name} size="sm" />,
              value: Number(r.cost),
              onOpen: () => void navigate({ to: "/usage", search: { ...span, ...(by === "model" ? { by } : { [by]: r.group, by: "model" }) } }),
            };
          })}
        />
      )}
    </Section>
  );
}

interface RouteRow {
  route: string;
  requests: number;
  errors: number;
  cost: number;
  daily: number[];
}

// BusiestRoutes are the six routes most is asked of.
function BusiestRoutes({ span }: { span: Span }) {
  const { t } = useTranslation();
  const q = useQuery(usageQuery({ ...rangeOf(span), by: "route", split: "day" }));
  const xs = days(span.from, span.to);
  const routes: RouteRow[] = [...byGroup(q.data?.rows ?? []).entries()]
    .map(([route, rows]) => {
      const perDay = new Map(rows.map((r) => [r.split ?? "", r.requests]));
      return {
        route,
        requests: rows.reduce((n, r) => n + r.requests, 0),
        errors: rows.reduce((n, r) => n + r.errors, 0),
        cost: rows.reduce((n, r) => n + Number(r.cost), 0),
        daily: xs.map((x) => perDay.get(x) ?? 0),
      };
    })
    .sort((a, b) => b.requests - a.requests)
    .slice(0, 6);
  // The same columns from render to render, so that a link in the table keeps
  // the focus when the figures are read again.
  const routeColumns = useMemo(() => {
    const col = columns<RouteRow>();
    return col.columns([
      col.accessor("route", {
        header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.route")} />,
        cell: ({ getValue }) =>
          getValue() ? (
            <Link to="/routes/$name" params={{ name: getValue() }} title={getValue()} className="flex max-w-56 items-center gap-2.5 font-medium hover:underline @max-md/table:max-w-32">
              <RouteMark name={getValue()} />
              <span className="truncate">{getValue()}</span>
            </Link>
          ) : (
            <span className="text-muted-foreground">{t("overview.unrouted")}</span>
          ),
      }),
      col.display({ id: "trend", header: () => <span className="sr-only">{t("overview.trend")}</span>, cell: ({ row }) => <Sparkline values={row.original.daily} height={24} className="w-22" />, meta: { className: "@max-xl/table:hidden" } }),
      col.accessor("requests", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.requests")} />, cell: ({ getValue }) => count(getValue()), meta: { align: "right" } }),
      col.accessor((r) => (r.requests ? r.errors / r.requests : 0), {
        id: "errorRate",
        header: ({ column }) => <DataTableColumnHeader column={column} title={t("overview.failedShort")} />,
        cell: ({ row: { original: r } }) => <span className={r.errors / Math.max(1, r.requests) >= 0.05 ? "font-medium text-destructive" : "text-muted-foreground"}>{percent(r.errors, r.requests)}</span>,
        meta: { align: "right" },
      }),
      col.accessor("cost", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.cost")} />, cell: ({ getValue }) => money(getValue()), meta: { align: "right" } }),
    ]);
  }, [t]);
  return (
    <Section
      flush
      title={t("overview.busiestRoutes")}
      action={
        <Link to="/usage" search={{ from: span.from, to: span.to, by: "route" }} className={moreLink}>
          {t("overview.allUsage")}
        </Link>
      }
    >
      <DataTable columns={routeColumns} data={routes} rowId={(r) => r.route} loading={q.isPending} error={q.error} empty={t("overview.noRequests")} />
    </Section>
  );
}

// Gateway is how the providers and their credentials stand, beside weir's
// drawing.
function Gateway() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const providers = useQuery(providersQuery);
  const list = providers.data ?? [];
  const states = list.map(stateOf);
  const credentials = list.flatMap((p) => (p.credentials ?? []).map((c) => !p.disabled && !c.disabled));
  const open = () => void navigate({ to: "/providers" });
  const part = (key: string, label: string, n: number, tone: StatePart["tone"]): StatePart => ({ key, label, count: n, tone, onOpen: open });
  return (
    <Section
      title={t("overview.gateway")}
      action={
        <Link to="/capacity" className={moreLink}>
          {t("overview.live")}
        </Link>
      }
    >
      <div className="flex items-center gap-4">
        <Picture />
        <p className="text-xs text-pretty text-muted-foreground">{t("overview.gatewayHint")}</p>
      </div>
      {providers.isPending ? (
        <Skeleton className="h-28 w-full" />
      ) : providers.error ? (
        <ErrorAlert error={providers.error} />
      ) : (
        <>
          <StateBar label={t("nav.pages.providers")} parts={[part("ok", t("overview.stateOn"), states.filter((s) => s === "ok").length, "ok"), part("partial", t("overview.flow.partial"), states.filter((s) => s === "partial").length, "warn"), part("off", t("common.off"), states.filter((s) => s === "off").length, "bad")]}>
            <h3 className="text-sm font-medium">{t("nav.pages.providers")}</h3>
          </StateBar>
          <StateBar label={t("overview.credentials")} parts={[part("ok", t("overview.stateOn"), credentials.filter(Boolean).length, "ok"), part("off", t("common.off"), credentials.filter((on) => !on).length, "bad")]}>
            <h3 className="text-sm font-medium">{t("overview.credentials")}</h3>
          </StateBar>
        </>
      )}
    </Section>
  );
}
