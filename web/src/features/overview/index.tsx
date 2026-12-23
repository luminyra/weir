import { DataTableColumnHeader } from "@luminyra/console/data-table/column-header";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { EmptyState } from "@luminyra/console/empty-state";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { columns } from "@luminyra/console/lib/table";
import { Count, Counts, moreLink, overviewColumns, Picture } from "@luminyra/console/overview";
import { PageHeader } from "@luminyra/console/page-header";
import { Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Waypoints } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { Sparkline } from "@/components/charts/sparkline";
import { RangeSelect } from "@/components/range-select";
import type { UsageRow } from "@/lib/api";
import { buildFlow, type NodeState } from "@/lib/flow";
import { count, dayAfter, days, millis, money, percent, shortDay, utcDay } from "@/lib/format";
import { appsQuery, providersQuery, statusQuery, usageQuery } from "@/lib/queries";
import { fallback, fromOf } from "@/lib/range";
import { byGroup } from "@/lib/series";

import { FlowView } from "./flow-view";
import { GettingStarted } from "./getting-started";
import { Pending } from "./todos";

const page = getRouteApi("/admin/");

interface Span {
  from: string;
  to: string;
}

const rangeOf = ({ from, to }: Span) => ({ from, to: dayAfter(to) });

// Overview answers, for the range at its top: how much is asked, what it
// costs, how much fails and how long it takes; then what needs doing, where
// the requests went and which routes are busiest. The charts per day are on
// the usage page. Every block reads for itself, so that one that is slow or
// cannot be read leaves the others standing.
export function Overview() {
  const { t } = useTranslation();
  const search = page.useSearch();
  const span: Span = { from: search.from ?? fromOf(fallback), to: search.to ?? utcDay(0) };
  const byDay = useQuery(usageQuery({ ...rangeOf(span), by: "day" }));
  return (
    <>
      <PageHeader title={t("nav.pages.overview")} description={<Headline byDay={byDay} span={span} />} actions={<RangeSelect />} />
      <ErrorAlert error={byDay.error} className="mb-5" />
      <GettingStarted requests={byDay.data?.total_requests} />
      <div className={overviewColumns}>
        <div>
          <Pending />
          <Traffic span={span} />
          <BusiestRoutes span={span} />
        </div>
        <div>
          <Gateway />
        </div>
      </div>
    </>
  );
}

// Headline is the range in four figures, the last day beside those that add up.
function Headline({ byDay, span: { from, to } }: { byDay: UseQueryResult<{ rows: UsageRow[]; total_requests: number; total_cost: string }>; span: Span }) {
  const { t } = useTranslation();
  if (!byDay.data) return <Counts>{null}</Counts>;
  const { rows, total_requests: total, total_cost: cost } = byDay.data;
  const errors = rows.reduce((n, r) => n + r.errors, 0);
  const last = rows.find((r) => r.group === to);
  const day = to === utcDay(0) ? t("overview.todayName") : shortDay(to);
  // The medians of the days, each weighing as much as it has requests.
  const timed = rows.filter((r) => r.duration_p50_ms > 0);
  const median = timed.reduce((n, r) => n + r.duration_p50_ms * r.requests, 0) / Math.max(1, timed.reduce((n, r) => n + r.requests, 0));
  return (
    <>
      <Counts>
        <Count label={t("common.requests")} note={t("overview.onDay", { value: count(last?.requests ?? 0), day })}>{count(total)}</Count>
        <Count label={t("common.cost")} note={t("overview.onDay", { value: money(last?.cost ?? "0"), day })}>{money(cost)}</Count>
        <Count label={t("overview.failedFigure")} tone={total && errors / total >= 0.05 ? "bad" : undefined}>{percent(errors, total)}</Count>
        <Count label={t("overview.medianDuration")}>{median ? millis(Math.round(median)) : "—"}</Count>
      </Counts>
      <span className="sr-only">{t("overview.range", { from: shortDay(from), to: shortDay(to) })}</span>
    </>
  );
}

// Traffic is where the range's requests went.
function Traffic({ span }: { span: Span }) {
  const { t } = useTranslation();
  const [view, setView] = useState<"flow" | "table">("flow");
  const appRoute = useQuery(usageQuery({ ...rangeOf(span), by: "application", split: "route" }));
  const routeProvider = useQuery(usageQuery({ ...rangeOf(span), by: "route", split: "provider" }));
  // Names and states come as they may: ids and "on" stand in for them.
  const providers = useQuery(providersQuery);
  const apps = useQuery(appsQuery);
  const flow = useMemo(() => {
    if (!appRoute.data || !routeProvider.data) return undefined;
    const appNames = new Map((apps.data ?? []).map((a) => [a.id, a.name]));
    const state = new Map<string, NodeState>(
      (providers.data ?? []).map((p) => {
        const creds = p.credentials ?? [];
        return [p.name, p.disabled || (creds.length > 0 && creds.every((c) => c.disabled)) ? "off" : creds.some((c) => c.disabled) ? "partial" : "ok"];
      }),
    );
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
  return (
    <Section
      title={t("overview.flow.title")}
      description={t("overview.flow.note")}
      action={
        <Segmented
          className="max-sm:hidden"
          label={t("overview.flow.view")}
          value={view}
          onChange={setView}
          items={[
            { value: "flow", label: t("overview.flow.asFlow") },
            { value: "table", label: t("overview.flow.asTable") },
          ]}
        />
      }
    >
      <ErrorAlert error={error} />
      {!flow ? (
        !error && <Skeleton className="h-72 w-full" />
      ) : flow.total === 0 ? (
        <EmptyState icon={Waypoints}>{t("overview.noRequests")}</EmptyState>
      ) : (
        <>
          <FlowView flow={flow} view={view} />
          <ul className="flex flex-wrap gap-x-5 gap-y-1 text-xs text-muted-foreground" aria-label={t("overview.flow.legend")}>
            <li className="flex items-center gap-1.5">
              <span className="h-2 w-4 rounded-full bg-flow/40" aria-hidden="true" />
              {t("overview.flow.healthy")}
            </li>
            <li className="flex items-center gap-1.5">
              <span className="h-2 w-4 rounded-full bg-destructive/60" aria-hidden="true" />
              {t("overview.flow.broken")}
            </li>
          </ul>
        </>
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
            <Link to="/routes/$name" params={{ name: getValue() }} title={getValue()} className="block max-w-56 truncate font-medium hover:underline @max-md/table:max-w-24">
              {getValue()}
            </Link>
          ) : (
            <span className="text-muted-foreground">{t("overview.unrouted")}</span>
          ),
      }),
      col.display({ id: "trend", header: () => <span className="sr-only">{t("overview.trend")}</span>, cell: ({ row }) => <Sparkline values={row.original.daily} stroke="var(--flow)" width={88} />, meta: { className: "@max-xl/table:hidden" } }),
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

// Gateway is what weir serves with, beside its drawing.
function Gateway() {
  const { t } = useTranslation();
  const status = useQuery(statusQuery);
  const providers = useQuery(providersQuery);
  const apps = useQuery(appsQuery);
  const credentials = providers.data?.flatMap((p) => p.credentials ?? []);
  const on = (xs: { disabled?: boolean }[]) => t("overview.onOf", { on: xs.filter((x) => !x.disabled).length, total: xs.length });
  const fact = (q: { isPending: boolean }, value: string | undefined) => (q.isPending ? <Skeleton className="h-4 w-14" /> : (value ?? "—"));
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
      <Facts
        align="end"
        items={[
          [t("nav.pages.providers"), fact(providers, providers.data && on(providers.data))],
          [t("overview.credentials"), fact(providers, credentials && on(credentials))],
          [t("nav.pages.routes"), fact(status, status.data && count(status.data.routes))],
          [t("overview.flow.applications"), fact(apps, apps.data && count(apps.data.length))],
        ]}
      />
    </Section>
  );
}
