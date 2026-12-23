import { DocumentTitle } from "@luminyra/console/console";
import { DataTableColumnHeader } from "@luminyra/console/data-table/column-header";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { EmptyState } from "@luminyra/console/empty-state";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { columns } from "@luminyra/console/lib/table";
import { FigureValue, Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { Alert, AlertDescription, AlertTitle } from "@luminyra/console/ui/alert";
import { Badge } from "@luminyra/console/ui/badge";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Activity, CircleAlert, CircleCheck, CircleDollarSign, type LucideIcon, Timer, TriangleAlert, Waypoints } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { ProviderMark } from "@/components/brand";
import { color } from "@/components/charts/colors";
import { chartHeight } from "@/components/charts/height";
import { Sparkline } from "@/components/charts/sparkline";
import { type Row, TimeChart } from "@/components/charts/time-chart";
import { RangeSelect } from "@/components/range-select";
import { Meter, MeterLabel } from "@/components/ui/meter";
import { useWindowName } from "@/features/budgets/limits";
import { Activity as ActivityPanel, CacheTrend, CostShare } from "@/features/insights/panels";
import { api, type Quota, type UsageRow } from "@/lib/api";
import { buildFlow, type NodeState } from "@/lib/flow";
import { compactMoney, count, dayAfter, days, millis, money, percent, relative, shortDay, utcDay } from "@/lib/format";
import { appsQuery, budgetsQuery, providersQuery, usageQuery, statusQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { fallback, fromOf } from "@/lib/range";
import { byGroup } from "@/lib/series";

import { FlowView } from "./flow-view";
import { GettingStarted } from "./getting-started";

const page = getRouteApi("/admin/");

interface RouteRow {
  route: string;
  requests: number;
  errors: number;
  cost: number;
  daily: number[];
}

// A day costs unusually much when it is more than two standard
// deviations above the range's mean.
function unusual(values: number[]): number {
  const priced = values.filter((v) => v > 0);
  if (priced.length < 7) return Infinity;
  const mean = priced.reduce((a, b) => a + b, 0) / priced.length;
  const sd = Math.sqrt(priced.reduce((a, b) => a + (b - mean) ** 2, 0) / priced.length);
  return mean + 2 * sd;
}

// Overview answers, for the range in the top bar: is traffic flowing,
// what does it cost, and what is broken. The ticket of weir's own on top
// holds the four headline numbers.
export function Overview() {
  const { t } = useTranslation();
  const windowName = useWindowName();
  const search = page.useSearch();
  const today = utcDay(0);
  const from = search.from ?? fromOf(fallback);
  const to = search.to ?? today;
  const range = { from, to: dayAfter(to) };
  const xs = days(from, to);
  const [view, setView] = useState<"flow" | "table">("flow");
  const status = useQuery(statusQuery);
  const byDay = useQuery(usageQuery({ ...range, by: "day" }));
  const routeDays = useQuery(usageQuery({ ...range, by: "route", split: "day" }));
  const appRoute = useQuery(usageQuery({ ...range, by: "application", split: "route" }));
  const routeProvider = useQuery(usageQuery({ ...range, by: "route", split: "provider" }));
  const providers = useQuery(providersQuery);
  const apps = useQuery(appsQuery);
  const budgets = useQuery(budgetsQuery);
  const quotas = useQuery({ queryKey: qk.quota(), queryFn: () => api.get<{ quotas: Quota[] }>("/weir/v1/admin/quota").then((r) => r.quotas) });

  const dayRows = new Map((byDay.data?.rows ?? []).map((r) => [r.group, r]));
  const daily: Row[] = xs.map((x) => {
    const r = dayRows.get(x);
    return { x, ok: (r?.requests ?? 0) - (r?.errors ?? 0), errors: r?.errors ?? 0, cost: Number(r?.cost ?? 0), p50: r?.duration_p50_ms ?? 0, p95: r?.duration_p95_ms ?? 0, ttft: r?.ttft_p50_ms ?? 0 };
  });
  const loadingDays = byDay.isPending;
  const total = byDay.data?.total_requests ?? 0;
  const errors = (byDay.data?.rows ?? []).reduce((n, r) => n + r.errors, 0);
  const last = dayRows.get(to);
  const recent = xs
    .slice(-7)
    .map((x) => dayRows.get(x))
    .filter((r): r is UsageRow => !!r && r.duration_p50_ms > 0);
  const latency = recent.length ? Math.round(recent.reduce((n, r) => n + r.duration_p50_ms * r.requests, 0) / recent.reduce((n, r) => n + r.requests, 0)) : 0;
  const high = unusual(daily.map((d) => Number(d.cost)));
  const anyHigh = daily.some((d) => Number(d.cost) > high);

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

  const routes: RouteRow[] = [...byGroup(routeDays.data?.rows ?? []).entries()]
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

  const off = (providers.data ?? []).flatMap((p) => [
    ...(p.disabled ? [{ id: p.id, provider: p.name, what: p.name, reason: p.disabled_reason, by: p.disabled_by }] : []),
    ...(p.credentials ?? []).filter((c) => c.disabled).map((c) => ({ id: c.id, provider: p.name, what: `${p.name} / ${c.label}`, reason: c.disabled_reason, by: c.disabled_by })),
  ]);
  const problems = (status.data?.problems.length ?? 0) + off.length;
  const tight = (budgets.data ?? [])
    .flatMap((b) => b.limits.map((l) => ({ b, l, used: Number(l.spent ?? 0) + Number(l.reserved ?? 0), max: Number(l.max) })))
    .filter((x) => x.max > 0 && x.used / x.max >= 0.7)
    .sort((a, b) => b.used / b.max - a.used / a.max);
  const quotaLow = (quotas.data ?? []).filter((q) => q.exhausted || q.error || (q.windows ?? []).some((w) => w.limit > 0 && w.used / w.limit >= 0.8));

  const col = columns<RouteRow>();
  const routeColumns = col.columns([
    col.accessor("route", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.route")} />,
      cell: ({ row }) => (
        <Link to="/routes/$name" params={{ name: row.original.route }} title={row.original.route} className="block max-w-56 truncate font-medium hover:underline @max-md/table:max-w-24">
          {row.original.route || t("overview.unrouted")}
        </Link>
      ),
    }),
    col.display({ id: "trend", header: () => <span className="sr-only">{t("overview.trend")}</span>, cell: ({ row }) => <Sparkline values={row.original.daily} stroke="var(--flow)" width={88} />, meta: { className: "max-sm:hidden @max-3xl/table:hidden" } }),
    col.accessor("requests", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.requests")} />, cell: ({ getValue }) => count(getValue()), meta: { align: "right" } }),
    col.accessor((r) => (r.requests ? r.errors / r.requests : 0), {
      id: "errorRate",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("overview.failedShort")} />,
      cell: ({ row: { original: r } }) => <span className={r.errors / Math.max(1, r.requests) >= 0.05 ? "font-medium text-destructive" : "text-muted-foreground"}>{percent(r.errors, r.requests)}</span>,
      meta: { align: "right" },
    }),
    col.accessor("cost", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.cost")} />, cell: ({ getValue }) => money(getValue()), meta: { align: "right" } }),
  ]);

  const failedShare = total ? errors / total : 0;
  const figures: { icon: LucideIcon; label: string; value: string; tone?: "alert"; sub: string }[] = [
    { icon: Activity, label: t("common.requests"), value: count(total), sub: t("overview.onDay", { value: count(last?.requests ?? 0), day: to === today ? t("overview.todayName") : shortDay(to) }) },
    { icon: CircleDollarSign, label: t("common.cost"), value: money(byDay.data?.total_cost ?? "0"), sub: t("overview.onDay", { value: money(last?.cost ?? "0"), day: to === today ? t("overview.todayName") : shortDay(to) }) },
    { icon: TriangleAlert, label: t("overview.failedFigure"), value: percent(errors, total), tone: failedShare >= 0.05 ? "alert" : undefined, sub: t("overview.failed", { count: errors, value: count(errors) }) },
    { icon: Timer, label: t("overview.medianDuration"), value: millis(latency), sub: t("overview.medianDurationNote") },
  ];
  return (
    <>
      <DocumentTitle>{t("nav.pages.overview")}</DocumentTitle>
      <section className="ticket mb-6 grid overflow-hidden rounded-3xl bg-ticket [--notch:12px] [--art:17rem] [--stub:calc(100%-var(--art))] max-lg:mask-none lg:grid-cols-[1fr_var(--art)] xl:[--art:24rem]">
        <div className="flex min-w-0 flex-col p-5 sm:p-8 xl:p-10">
          <div className="flex flex-wrap items-start justify-between gap-4">
            <div className="min-w-0">
              <h1 className="text-title">{t("nav.pages.overview")}</h1>
              <p className="mt-1 text-muted-foreground">{t("overview.range", { from: shortDay(from), to: shortDay(to) })}</p>
            </div>
            <RangeSelect />
          </div>
          <dl className="mt-8 grid flex-1 grid-cols-2 content-end gap-x-6 sm:gap-x-10">
            {figures.map((f) => (
              <div key={f.label} className="flex min-w-0 flex-col border-t border-ticket-line pt-3 pb-4">
                <dt className="flex items-center gap-2 text-sm text-muted-foreground">
                  <f.icon className="size-4 shrink-0 max-sm:hidden" aria-hidden="true" />
                  <span className="truncate">{f.label}</span>
                </dt>
                <dd className="flex min-w-0 flex-col">
                  {loadingDays ? <Skeleton className="mt-1 h-9 w-28 bg-ticket-line/60" /> : <FigureValue value={f.value} tone={f.tone} className="mt-1" />}
                  <span className="mt-0.5 line-clamp-2 min-h-4 text-xs text-muted-foreground tabular-nums">{f.sub}</span>
                </dd>
              </div>
            ))}
          </dl>
        </div>
        <div className="drawing hidden items-center border-l-2 border-dashed border-background lg:grid">
          <img src={`${import.meta.env.BASE_URL}cover.webp`} alt="" width={640} height={480} className="w-full" />
        </div>
      </section>
      <ErrorAlert error={status.error ?? byDay.error ?? appRoute.error ?? routeProvider.error} className="mb-4" />
      <GettingStarted requests={total} />

      {problems > 0 && (
        <Alert variant="destructive" className="mb-6">
          <CircleAlert />
          <AlertTitle>{t("overview.attention", { count: problems })}</AlertTitle>
          <AlertDescription>
            <ul className="mt-1 flex flex-col gap-1.5">
              {status.data?.problems.map((p) => {
                // "route x: what is wrong": the subject, then why, as the
                // other items read.
                const [what, ...why] = p.split(": ");
                return (
                  <li key={p} className="flex flex-col sm:flex-row sm:gap-2">
                    <span className="shrink-0 font-medium text-foreground">{why.length ? what : p}</span>
                    {why.length > 0 && <span className="line-clamp-2 [overflow-wrap:anywhere] text-muted-foreground">{why.join(": ")}</span>}
                  </li>
                );
              })}
              {off.map((o) => (
                <li key={o.id} className="flex flex-col sm:flex-row sm:gap-2">
                  <Link to="/providers/$name" params={{ name: o.provider }} className="shrink-0 font-medium text-foreground underline-offset-4 hover:underline">
                    {o.what}
                  </Link>
                  <span className="line-clamp-2 break-words text-muted-foreground">
                    {o.reason}
                    {o.by && <> ({o.by === "auto" ? t("overview.offByWeir") : t("overview.offByAdmin")})</>}
                  </span>
                </li>
              ))}
            </ul>
          </AlertDescription>
        </Alert>
      )}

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
        {!flow ? (
          <Skeleton className="h-72 w-full" />
        ) : flow.total === 0 ? (
          <EmptyState icon={Waypoints}>{t("overview.noRequests")}</EmptyState>
        ) : (
          <FlowView flow={flow} view={view} />
        )}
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
      </Section>

      <div className="paired mt-6 grid gap-6 lg:grid-cols-2">
        <Section title={t("overview.requestsPerDay")} description={t("overview.requestsNote")}>
          <div className="flex flex-col">
            <TimeChart data={daily} loading={loadingDays} kind="area" axis={false} syncId="overview" series={[{ key: "ok", label: t("overview.succeeded"), color: "var(--flow)" }]} format={(v) => count(v)} height={chartHeight - 84} empty={t("overview.noRequests")} />
            <p className="mt-1 pl-14 text-xs text-muted-foreground">{t("overview.failedSeries")}</p>
            <TimeChart data={daily} loading={loadingDays} kind="bar" syncId="overview" series={[{ key: "errors", label: t("overview.failedSeries"), color: "var(--destructive)" }]} format={(v) => count(v)} height={64} empty={t("overview.noFailures")} />
          </div>
        </Section>
        <Section
          title={t("overview.costPerDay")}
          description={anyHigh ? t("overview.costNoteHigh") : t("overview.costNote")}
          action={
            <ul className="flex gap-4 text-xs text-muted-foreground">
              <li className="flex items-center gap-1.5">
                <span className="size-2.5 rounded-[3px] bg-flow" aria-hidden="true" />
                {to === today ? t("overview.todayName") : shortDay(to)}
              </li>
              {anyHigh && (
                <li className="flex items-center gap-1.5">
                  <span className="size-2.5 rounded-[3px] bg-chart-2" aria-hidden="true" />
                  {t("overview.unusual")}
                </li>
              )}
            </ul>
          }
        >
          <TimeChart
            data={daily}
            loading={loadingDays}
            kind="bar"
            series={[{ key: "cost", label: t("common.cost"), color: "var(--chart-quiet)" }]}
            fill={(r, i) => (i === daily.length - 1 ? "var(--flow)" : Number(r.cost) > high ? "var(--chart-2)" : undefined)}
            format={compactMoney}
            height={chartHeight}
            empty={t("overview.noPriced")}
          />
        </Section>
      </div>

      <div className="paired mt-6 grid gap-6 lg:grid-cols-2">
        <Section title={t("overview.duration")} description={t("overview.durationNote")}>
          <TimeChart
            data={daily}
            loading={loadingDays}
            kind="line"
            syncId="latency"
            series={[
              { key: "p50", label: t("overview.durationMedian"), color: color(0) },
              { key: "ttft", label: t("overview.ttftMedian"), color: color(2) },
            ]}
            format={millis} unit="ms"
            height={chartHeight}
            empty={t("overview.noSuccessful")}
          />
        </Section>
        <Section title={t("overview.durationP95")} description={t("overview.durationP95Note")}>
          <TimeChart data={daily} loading={loadingDays} kind="line" syncId="latency" legend series={[{ key: "p95", label: t("overview.durationP95"), color: color(5), dashed: true }]} format={millis} unit="ms" height={chartHeight} empty={t("overview.noSuccessful")} />
        </Section>
      </div>

      <div className="paired mt-6 grid gap-6 lg:grid-cols-2">
        <ActivityPanel path="/weir/v1/admin/usage/recent" />
        <CacheTrend days={xs.map((x) => ({ x, row: dayRows.get(x) }))} />
      </div>

      <div className="mt-6 grid gap-6 lg:grid-cols-12">
        <Section flush className="lg:col-span-7" title={t("overview.busiestRoutes")}>
          <DataTable columns={routeColumns} data={routes} rowId={(r) => r.route} loading={routeDays.isPending} empty={t("overview.noRequests")} />
        </Section>
        <div className="lg:col-span-5">
          <CostShare range={range} />
        </div>
      </div>

      <Section className="mt-6" title={t("overview.budgetsAndAllowances")} description={t("overview.budgetsNote")}>
        {tight.length === 0 && quotaLow.length === 0 ? (
          <EmptyState icon={CircleCheck} className="py-6">{t("overview.allRoom")}</EmptyState>
        ) : (
          <ul className="grid gap-x-8 gap-y-5 sm:grid-cols-2 lg:grid-cols-3">
            {tight.slice(0, 6).map(({ b, l, used, max }) => (
              <li key={b.subject + l.window} className="flex flex-col gap-2">
                <Link to="/budgets" className="truncate text-sm font-medium hover:underline">
                  {b.name ?? b.subject} <span className="font-normal text-muted-foreground">{windowName(l.window)}</span>
                </Link>
                <Meter value={used} max={max}>
                  <MeterLabel>
                    <span>
                      {money(used)} / {money(max)}
                    </span>
                    <span>{percent(used, max)}</span>
                  </MeterLabel>
                </Meter>
              </li>
            ))}
            {quotaLow.slice(0, 6).map((q) => (
              <li key={q.credential_id} className="flex flex-col gap-2">
                <Link to="/providers/$name" params={{ name: q.provider ?? "" }} className="truncate text-sm font-medium hover:underline">
                  <ProviderMark provider={q.provider} size="xs" className="mr-1.5 inline-block align-[-2px]" />
                  {q.provider} <span className="font-normal text-muted-foreground">{q.credential}</span>
                </Link>
                {q.error ? (
                  <Badge variant="destructive">{t("overview.readFailed")}</Badge>
                ) : q.exhausted ? (
                  <Badge variant="destructive">{t("common.spent")}</Badge>
                ) : (
                  (q.windows ?? []).slice(0, 1).map((w) => (
                    <Meter key={w.name} value={w.used} max={w.limit}>
                      <MeterLabel>
                        <span>{w.name}</span>
                        <span>{w.resets_at ? relative(w.resets_at) : ""}</span>
                      </MeterLabel>
                    </Meter>
                  ))
                )}
              </li>
            ))}
          </ul>
        )}
      </Section>
    </>
  );
}
