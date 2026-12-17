import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Activity, CircleCheck, CircleDollarSign, Gauge, TriangleAlert } from "lucide-react";
import { useTranslation } from "react-i18next";

import { BarList, type Share } from "@/components/charts/bar-list";
import { Sparkline } from "@/components/charts/sparkline";
import { color } from "@/components/charts/colors";
import { type Row, TimeChart } from "@/components/charts/time-chart";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { PageHeader } from "@/components/page-header";
import { StatCard } from "@/components/stat-card";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia } from "@/components/ui/empty";
import { Meter, MeterLabel } from "@/components/ui/meter";
import { useWindowName } from "@/features/budgets/limits";
import { api, type Quota, type Summary, type UsageRow } from "@/lib/api";
import { compactMoney, count, dayAfter, days, millis, money, percent, relative, utcDay } from "@/lib/format";
import { budgetsQuery, providersQuery } from "@/lib/queries";
import { byGroup } from "@/lib/series";

interface Status {
  routes: number;
  problems: string[];
  budgets: boolean;
}

interface RouteRow {
  route: string;
  requests: number;
  errors: number;
  cost: number;
  daily: number[];
}

const usage = (query: Record<string, string>) => ({
  queryKey: ["usage", "/weir/v1/admin/usage", query],
  queryFn: () => api.get<Summary>("/weir/v1/admin/usage", query),
});

// Overview is the last 30 days of the gateway at a glance.
export function Overview() {
  const { t } = useTranslation();
  const windowName = useWindowName();
  const from = utcDay(29);
  const today = utcDay(0);
  const range = { from, to: dayAfter(today) };
  const xs = days(from, today);
  const status = useQuery({ queryKey: ["status"], queryFn: () => api.get<Status>("/weir/v1/admin/status") });
  const byDay = useQuery(usage({ ...range, by: "day" }));
  const byModel = useQuery(usage({ ...range, by: "model" }));
  const routeDays = useQuery(usage({ ...range, by: "route", split: "day" }));
  const providers = useQuery(providersQuery);
  const budgets = useQuery(budgetsQuery);
  const quotas = useQuery({ queryKey: ["quota"], queryFn: () => api.get<{ quotas: Quota[] }>("/weir/v1/admin/quota").then((r) => r.quotas) });

  const dayRows = new Map((byDay.data?.rows ?? []).map((r) => [r.group, r]));
  const daily: Row[] = xs.map((x) => {
    const r = dayRows.get(x);
    return { x, ok: (r?.requests ?? 0) - (r?.errors ?? 0), errors: r?.errors ?? 0, cost: Number(r?.cost ?? 0), p50: r?.duration_p50_ms ?? 0, p95: r?.duration_p95_ms ?? 0, ttft: r?.ttft_p50_ms ?? 0 };
  });
  const loadingDays = byDay.isPending;
  const total = byDay.data?.total_requests ?? 0;
  const errors = (byDay.data?.rows ?? []).reduce((n, r) => n + r.errors, 0);
  const todayRow = dayRows.get(today);
  const recent = xs
    .slice(-7)
    .map((x) => dayRows.get(x))
    .filter((r): r is UsageRow => !!r && r.duration_p50_ms > 0);
  const latency = recent.length ? Math.round(recent.reduce((n, r) => n + r.duration_p50_ms * r.requests, 0) / recent.reduce((n, r) => n + r.requests, 0)) : 0;

  const routes: RouteRow[] = [...byGroup(routeDays.data?.rows ?? []).entries()]
    .map(([route, rows]) => {
      const perDay = new Map(rows.map((r) => [r.split ?? "", r.requests]));
      return {
        route,
        requests: rows.reduce((n, r) => n + r.requests, 0),
        errors: rows.reduce((n, r) => n + r.errors, 0),
        cost: rows.reduce((n, r) => n + Number(r.cost), 0),
        daily: xs.slice(-14).map((x) => perDay.get(x) ?? 0),
      };
    })
    .sort((a, b) => b.requests - a.requests)
    .slice(0, 6);

  const models = byModel.data?.rows ?? [];
  const shares: Share[] = models.slice(0, 5).map((r, i) => ({ key: r.group, label: <code className="font-mono text-[13px]">{r.group || t("overview.unrouted")}</code>, value: Number(r.cost), color: color(i) }));
  const rest = models.slice(5).reduce((n, r) => n + Number(r.cost), 0);
  if (rest > 0) shares.push({ key: "other", label: <span className="text-muted-foreground">{t("overview.moreModels", { count: models.length - 5 })}</span>, value: rest, color: color(-1) });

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
        <Link to="/routes/$name" params={{ name: row.original.route }} className="font-mono text-[13px] whitespace-nowrap hover:underline">
          {row.original.route || "—"}
        </Link>
      ),
    }),
    col.display({ id: "trend", header: t("overview.last14Days"), cell: ({ row }) => <Sparkline values={row.original.daily} stroke={color(1)} /> }),
    col.accessor("requests", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.requests")} />, cell: ({ getValue }) => count(getValue()), meta: { align: "right" } }),
    col.accessor((r) => (r.requests ? r.errors / r.requests : 0), {
      id: "errorRate",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.errorRate")} />,
      cell: ({ row: { original: r } }) => <span className={r.errors / Math.max(1, r.requests) >= 0.05 ? "text-destructive" : ""}>{percent(r.errors, r.requests)}</span>,
      meta: { align: "right" },
    }),
    col.accessor("cost", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.cost")} />, cell: ({ getValue }) => money(getValue()), meta: { align: "right" } }),
  ]);

  return (
    <>
      <PageHeader title={t("nav.pages.overview")} description={t("overview.description")} />
      <ErrorAlert error={status.error ?? byDay.error} className="mb-4" />
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <StatCard
          icon={Activity}
          loading={loadingDays}
          label={t("common.requests")}
          value={count(total)}
          sub={t("overview.today", { value: count(todayRow?.requests ?? 0) })}
          trend={<Sparkline values={daily.slice(-14).map((d) => Number(d.ok) + Number(d.errors))} stroke={color(1)} width={72} height={28} />}
        />
        <StatCard
          icon={CircleDollarSign}
          loading={loadingDays}
          label={t("common.cost")}
          value={money(byDay.data?.total_cost ?? "0")}
          sub={t("overview.today", { value: money(todayRow?.cost ?? "0") })}
          trend={<Sparkline values={daily.slice(-14).map((d) => Number(d.cost))} stroke={color(0)} width={72} height={28} />}
        />
        <StatCard icon={TriangleAlert} loading={loadingDays} label={t("common.errorRate")} value={percent(errors, total)} sub={t("overview.failed", { count: errors, value: count(errors) })} />
        <StatCard icon={Gauge} loading={loadingDays} label={t("overview.medianDuration")} value={millis(latency)} sub={t("overview.medianDurationNote")} />
      </div>

      {problems > 0 && (
        <Card className="mt-4 gap-0 pb-0">
          <CardHeader className="border-b">
            <CardTitle className="flex items-center gap-2">
              {t("overview.attention")}
              <Badge variant="destructive">{problems}</Badge>
            </CardTitle>
          </CardHeader>
          <ul className="divide-y">
            {status.data?.problems.map((p) => (
              <li key={p} className="flex gap-3 px-6 py-2.5 text-sm">
                <Badge variant="warning">{t("overview.config")}</Badge>
                {p}
              </li>
            ))}
            {off.map((o) => (
              <li key={o.id} className="flex items-start gap-3 px-6 py-2.5 text-sm">
                <Badge variant="destructive" className="mt-0.5">
                  {t("common.off")}
                </Badge>
                <div className="min-w-0">
                  <Link to="/providers/$name" params={{ name: o.provider }} className="font-medium text-link hover:underline">
                    {o.what}
                  </Link>
                  <p className="line-clamp-2 break-words text-muted-foreground">
                    {o.reason}
                    {o.by ? ` · ${o.by === "auto" ? t("overview.offByWeir") : t("overview.offByAdmin")}` : ""}
                  </p>
                </div>
              </li>
            ))}
          </ul>
        </Card>
      )}

      <Card className="mt-4">
        <CardHeader>
          <CardTitle>{t("overview.requestsPerDay")}</CardTitle>
        </CardHeader>
        <CardContent>
          <TimeChart
            data={daily}
            loading={loadingDays}
            stacked
            series={[
              { key: "ok", label: t("overview.succeeded"), color: color(1) },
              { key: "errors", label: t("overview.failedSeries"), color: "var(--destructive)" },
            ]}
            format={(v) => count(v)}
            empty={t("overview.noRequests")}
          />
        </CardContent>
      </Card>

      <div className="mt-4 grid gap-4 lg:grid-cols-5">
        <Card className="lg:col-span-3">
          <CardHeader>
            <CardTitle>{t("overview.costPerDay")}</CardTitle>
          </CardHeader>
          <CardContent>
            <TimeChart data={daily} loading={loadingDays} kind="bar" series={[{ key: "cost", label: t("common.cost"), color: color(0) }]} format={compactMoney} height={300} empty={t("overview.noPriced")} />
          </CardContent>
        </Card>
        <Card className="lg:col-span-2">
          <CardHeader>
            <CardTitle>{t("overview.costByModel")}</CardTitle>
          </CardHeader>
          <CardContent>
            <BarList items={shares} format={(v) => money(v)} empty={t("overview.noPriced")} />
          </CardContent>
        </Card>
      </div>

      <Card className="mt-4">
        <CardHeader>
          <CardTitle>{t("overview.duration")}</CardTitle>
        </CardHeader>
        <CardContent>
          <TimeChart
            data={daily}
            loading={loadingDays}
            kind="line"
            series={[
              { key: "ttft", label: t("overview.ttftMedian"), color: color(2) },
              { key: "p50", label: t("overview.durationMedian"), color: color(1) },
              { key: "p95", label: t("overview.durationP95"), color: color(4) },
            ]}
            format={millis}
            height={200}
            empty={t("overview.noSuccessful")}
          />
        </CardContent>
      </Card>

      <div className="mt-4 grid gap-4 lg:grid-cols-5">
        <Card className="gap-0 pb-0 lg:col-span-3">
          <CardHeader className="border-b">
            <CardTitle>{t("overview.busiestRoutes")}</CardTitle>
          </CardHeader>
          <DataTable columns={routeColumns} data={routes} rowId={(r) => r.route} loading={routeDays.isPending} empty={t("overview.noRequests")} />
        </Card>
        <Card className="gap-0 pb-0 lg:col-span-2">
          <CardHeader className="border-b">
            <CardTitle>{t("overview.budgetsAndAllowances")}</CardTitle>
          </CardHeader>
          {tight.length === 0 && quotaLow.length === 0 ? (
            <Empty className="py-10">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <CircleCheck />
                </EmptyMedia>
                <EmptyDescription>{t("overview.allRoom")}</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <ul className="divide-y">
              {tight.slice(0, 6).map(({ b, l, used, max }) => (
                <li key={b.subject + l.window} className="flex flex-col gap-2 px-6 py-3">
                  <Link to="/budgets" className="text-sm hover:underline">
                    {b.name ?? b.subject} <span className="text-muted-foreground">· {windowName(l.window)}</span>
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
                <li key={q.credential_id} className="flex flex-col gap-2 px-6 py-3">
                  <Link to="/providers/$name" params={{ name: q.provider ?? "" }} className="text-sm hover:underline">
                    {q.provider} <span className="text-muted-foreground">· {q.credential}</span>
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
        </Card>
      </div>
    </>
  );
}
