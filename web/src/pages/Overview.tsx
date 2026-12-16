import { Activity, CircleCheck, CircleDollarSign, Gauge, TriangleAlert } from "lucide-react";

import { api, type Budget, type Provider, type Quota, type Summary, type UsageRow } from "../lib/api";
import { compactMoney, count, dayAfter, millis, money, percent, relative, utcDay } from "../lib/format";
import { useT } from "../lib/lang";
import { byGroup } from "../lib/series";
import { listAll, useLoad } from "../lib/use";
import { BarList, color, days, OTHER, type Row, Sparkline, TimeChart } from "../ui/charts";
import { Badge, Card, type Column, Empty, ErrorNote, Meter, Mono, PageHeader, Stat, Table } from "../ui/kit";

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

export function Overview() {
  const t = useT();
  const from = utcDay(29);
  const today = utcDay(0);
  const range = { from, to: dayAfter(today) };
  const xs = days(from, today);
  const status = useLoad(() => api.get<Status>("/weir/v1/admin/status"), []);
  const byDay = useLoad(() => api.get<Summary>("/weir/v1/admin/usage", { ...range, by: "day" }), []);
  const byModel = useLoad(() => api.get<Summary>("/weir/v1/admin/usage", { ...range, by: "model" }), []);
  const routeDays = useLoad(() => api.get<Summary>("/weir/v1/admin/usage", { ...range, by: "route", split: "day" }), []);
  const providers = useLoad(() => listAll<Provider>("/weir/v1/admin/providers", "providers"), []);
  const budgets = useLoad(() => listAll<Budget>("/weir/v1/admin/budgets", "budgets"), []);
  const quotas = useLoad(() => api.get<{ quotas: Quota[] }>("/weir/v1/admin/quota").then((r) => r.quotas), []);

  const dayRows = new Map((byDay.data?.rows ?? []).map((r) => [r.group, r]));
  const at = (x: string): UsageRow | undefined => dayRows.get(x);
  const daily: Row[] = xs.map((x) => {
    const r = at(x);
    return {
      x,
      ok: (r?.requests ?? 0) - (r?.errors ?? 0),
      errors: r?.errors ?? 0,
      cost: Number(r?.cost ?? 0),
      p50: r?.duration_p50_ms ?? 0,
      p95: r?.duration_p95_ms ?? 0,
      ttft: r?.ttft_p50_ms ?? 0,
    };
  });
  const loadingDays = !byDay.data && byDay.loading;
  const total = byDay.data?.total_requests ?? 0;
  const errors = (byDay.data?.rows ?? []).reduce((n, r) => n + r.errors, 0);
  const todayRow = at(today);
  const recent = xs.slice(-7).map(at).filter((r): r is UsageRow => !!r && r.duration_p50_ms > 0);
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
  const shares = models.slice(0, 5).map((r, i) => ({ key: r.group, label: <Mono>{r.group || t("unrouted", "未路由")}</Mono>, value: Number(r.cost), color: color(i) }));
  const rest = models.slice(5).reduce((n, r) => n + Number(r.cost), 0);
  if (rest > 0) shares.push({ key: OTHER, label: <span className="text-muted">{t(`${models.length - 5} more`, `其余 ${models.length - 5} 个`)}</span>, value: rest, color: color(-1) });

  const off = (providers.data ?? []).flatMap((p) => [
    ...(p.disabled ? [{ id: p.id, what: p.name, reason: p.disabled_reason, by: p.disabled_by }] : []),
    ...(p.credentials ?? []).filter((c) => c.disabled).map((c) => ({ id: c.id, what: `${p.name} / ${c.label}`, reason: c.disabled_reason, by: c.disabled_by })),
  ]);
  const problems = (status.data?.problems.length ?? 0) + off.length;
  const tight = (budgets.data ?? [])
    .flatMap((b) => b.limits.map((l) => ({ b, l, used: Number(l.spent ?? 0) + Number(l.reserved ?? 0), max: Number(l.max) })))
    .filter((x) => x.max > 0 && x.used / x.max >= 0.7)
    .sort((a, b) => b.used / b.max - a.used / a.max);
  const quotaLow = (quotas.data ?? []).filter((q) => q.exhausted || q.error || (q.windows ?? []).some((w) => w.limit > 0 && w.used / w.limit >= 0.8));

  const routeColumns: Column<RouteRow>[] = [
    { head: t("Route", "路由"), cell: (r) => <a href="#/routes" className="hover:underline"><Mono>{r.route || "—"}</Mono></a> },
    { head: t("Last 14 days", "近 14 天"), cell: (r) => <Sparkline values={r.daily} stroke={color(1)} /> },
    { head: t("Requests", "请求"), align: "right", cell: (r) => count(r.requests) },
    { head: t("Error rate", "错误率"), align: "right", cell: (r) => <span className={r.errors / Math.max(1, r.requests) >= 0.05 ? "text-danger" : ""}>{percent(r.errors, r.requests)}</span> },
    { head: t("Cost", "费用"), align: "right", cell: (r) => money(r.cost) },
  ];

  return (
    <>
      <PageHeader title={t("Overview", "概览")} description={t("The last 30 days of the gateway at a glance. Days are UTC.", "网关最近 30 天的整体情况，按 UTC 日期统计。")} />
      <ErrorNote error={status.error ?? byDay.error} />
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat
          icon={Activity}
          loading={loadingDays}
          label={t("Requests", "请求")}
          value={count(total)}
          sub={`${t("today", "今天")} ${count(todayRow?.requests ?? 0)}`}
          trend={<Sparkline values={daily.slice(-14).map((d) => Number(d.ok) + Number(d.errors))} stroke={color(1)} width={72} height={28} />}
        />
        <Stat
          icon={CircleDollarSign}
          loading={loadingDays}
          label={t("Cost", "费用")}
          value={money(byDay.data?.total_cost ?? "0")}
          sub={`${t("today", "今天")} ${money(todayRow?.cost ?? "0")}`}
          trend={<Sparkline values={daily.slice(-14).map((d) => Number(d.cost))} stroke={color(0)} width={72} height={28} />}
        />
        <Stat icon={TriangleAlert} loading={loadingDays} label={t("Error rate", "错误率")} value={percent(errors, total)} sub={t(`${count(errors)} failed`, `${count(errors)} 次失败`)} />
        <Stat icon={Gauge} loading={loadingDays} label={t("Median duration", "耗时中位数")} value={millis(latency)} sub={t("last 7 days, successful", "近 7 天成功请求")} />
      </div>

      {problems > 0 && (
        <Card title={<span className="flex items-center gap-2">{t("Needs attention", "需要处理")}<Badge tone="danger">{problems}</Badge></span>} className="mt-4">
          <ul className="divide-y divide-line">
            {status.data?.problems.map((p) => (
              <li key={p} className="flex gap-3 px-4 py-2.5 text-copy-14">
                <Badge tone="warning">{t("config", "配置")}</Badge>
                {p}
              </li>
            ))}
            {off.map((o) => (
              <li key={o.id} className="flex items-start gap-3 px-4 py-2.5 text-copy-14">
                <span className="pt-0.5"><Badge tone="danger">{t("off", "已停用")}</Badge></span>
                <div className="min-w-0">
                  <a className="text-label-14 text-accent-ink hover:underline" href="#/providers">{o.what}</a>
                  <p className="line-clamp-2 break-words text-muted">
                    {o.reason}
                    {o.by ? ` · ${o.by === "auto" ? t("turned off by weir", "由 weir 自动停用") : t("turned off by an admin", "由管理员停用")}` : ""}
                  </p>
                </div>
              </li>
            ))}
          </ul>
        </Card>
      )}

      <Card title={t("Requests per day", "每日请求")} className="mt-4">
        <div className="p-4">
          <TimeChart
            data={daily}
            loading={loadingDays}
            stacked
            series={[
              { key: "ok", label: t("Succeeded", "成功"), color: color(1) },
              { key: "errors", label: t("Failed", "失败"), color: "var(--lm-danger)" },
            ]}
            format={(v) => count(v)}
            empty={t("No requests yet.", "还没有请求。")}
          />
        </div>
      </Card>

      <div className="mt-4 grid gap-4 lg:grid-cols-5">
        <Card title={t("Cost per day", "每日费用")} className="lg:col-span-3">
          <div className="p-4">
            <TimeChart data={daily} loading={loadingDays} kind="bar" series={[{ key: "cost", label: t("Cost", "费用"), color: color(0) }]} format={compactMoney} height={300} empty={t("No priced requests yet.", "还没有计费请求。")} />
          </div>
        </Card>
        <Card title={t("Cost by model", "各模型费用")} className="lg:col-span-2">
          <BarList items={shares} format={(v) => money(v)} empty={t("No priced requests yet.", "还没有计费请求。")} />
        </Card>
      </div>

      <Card title={t("Duration", "耗时")} className="mt-4">
        <div className="p-4">
          <TimeChart
            data={daily}
            loading={loadingDays}
            kind="line"
            series={[
              { key: "ttft", label: t("First token, median", "首 token 中位数"), color: color(2) },
              { key: "p50", label: t("Duration, median", "耗时中位数"), color: color(1) },
              { key: "p95", label: t("Duration, 95th percentile", "耗时 P95"), color: color(4) },
            ]}
            format={millis}
            height={200}
            empty={t("No successful requests yet.", "还没有成功的请求。")}
          />
        </div>
      </Card>

      <div className="mt-4 grid gap-4 lg:grid-cols-5">
        <Card title={t("Busiest routes", "最忙的路由")} className="lg:col-span-3">
          <Table rows={routes} loading={routeDays.loading} columns={routeColumns} rowKey={(r) => r.route} empty={t("No requests yet.", "还没有请求。")} />
        </Card>
        <Card title={t("Budgets and allowances", "预算与额度")} className="lg:col-span-2">
          {tight.length === 0 && quotaLow.length === 0 ? (
            <Empty icon={CircleCheck}>{t("Every budget and allowance has room.", "所有预算和额度都还充足。")}</Empty>
          ) : (
            <ul className="divide-y divide-line">
              {tight.slice(0, 6).map(({ b, l, used, max }) => (
                <li key={b.subject + l.window} className="flex flex-col gap-2 px-4 py-3">
                  <a href="#/budgets" className="text-copy-14 hover:underline">
                    {b.name ?? b.subject} <span className="text-muted">· {l.window}</span>
                  </a>
                  <Meter used={used} limit={max} label={<><span>{money(used)} / {money(max)}</span><span>{percent(used, max)}</span></>} />
                </li>
              ))}
              {quotaLow.slice(0, 6).map((q) => (
                <li key={q.credential_id} className="flex flex-col gap-2 px-4 py-3">
                  <a href="#/providers" className="text-copy-14 hover:underline">
                    {q.provider} <span className="text-muted">· {q.credential}</span>
                  </a>
                  {q.error ? (
                    <Badge tone="danger">{t("read failed", "读取失败")}</Badge>
                  ) : q.exhausted ? (
                    <Badge tone="danger">{t("spent", "已用尽")}</Badge>
                  ) : (
                    (q.windows ?? []).slice(0, 1).map((w) => <Meter key={w.name} used={w.used} limit={w.limit} label={<><span>{w.name}</span><span>{w.resets_at ? relative(w.resets_at) : ""}</span></>} />)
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
