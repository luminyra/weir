import { Activity, CircleCheck, CircleDollarSign, HeartPulse, Route as RouteIcon } from "lucide-react";

import { api, type Budget, type Provider, type Quota, type Summary } from "../lib/api";
import { count, dayAfter, money, relative, utcDay } from "../lib/format";
import { useT } from "../lib/lang";
import { listAll, useLoad } from "../lib/use";
import { Bars, fillDays } from "../ui/charts";
import { Badge, Card, type Column, Empty, ErrorNote, Meter, Mono, PageHeader, Stat, Table } from "../ui/kit";

interface Status {
  routes: number;
  problems: string[];
  budgets: boolean;
}

export function Overview() {
  const t = useT();
  const from = utcDay(29);
  const range = { from, to: dayAfter(utcDay(0)) };
  const status = useLoad(() => api.get<Status>("/weir/v1/admin/status"), []);
  const byDay = useLoad(() => api.get<Summary>("/weir/v1/admin/usage", { ...range, by: "day" }), []);
  const byRoute = useLoad(() => api.get<Summary>("/weir/v1/admin/usage", { ...range, by: "route" }), []);
  const providers = useLoad(() => listAll<Provider>("/weir/v1/admin/providers", "providers"), []);
  const budgets = useLoad(() => listAll<Budget>("/weir/v1/admin/budgets", "budgets"), []);
  const quotas = useLoad(() => api.get<{ quotas: Quota[] }>("/weir/v1/admin/quota").then((r) => r.quotas), []);

  const today = byDay.data?.rows.find((r) => r.group === utcDay(0));
  const days = new Map((byDay.data?.rows ?? []).map((r) => [r.group, Number(r.cost)]));
  const off = (providers.data ?? []).flatMap((p) => [
    ...(p.disabled ? [{ id: p.id, what: p.name, reason: p.disabled_reason, by: p.disabled_by }] : []),
    ...(p.credentials ?? []).filter((c) => c.disabled).map((c) => ({ id: c.id, what: `${p.name} / ${c.label}`, reason: c.disabled_reason, by: c.disabled_by })),
  ]);
  const tight = (budgets.data ?? [])
    .flatMap((b) => b.limits.map((l) => ({ b, l, used: Number(l.spent ?? 0) + Number(l.reserved ?? 0), max: Number(l.max) })))
    .filter((x) => x.max > 0 && x.used / x.max >= 0.7)
    .sort((a, b) => b.used / b.max - a.used / a.max);
  const quotaLow = (quotas.data ?? []).filter((q) => q.exhausted || q.error || (q.windows ?? []).some((w) => w.limit > 0 && w.used / w.limit >= 0.8));

  const routeColumns: Column<Summary["rows"][number]>[] = [
    { head: t("Route", "路由"), cell: (r) => <Mono>{r.group || "—"}</Mono> },
    { head: t("Requests", "请求"), align: "right", cell: (r) => count(r.requests) },
    { head: t("Error rate", "错误率"), align: "right", cell: (r) => (r.requests ? `${((r.errors / r.requests) * 100).toFixed(1)}%` : "—") },
    { head: t("Cost", "费用"), align: "right", cell: (r) => money(r.cost) },
  ];

  return (
    <>
      <PageHeader title={t("Overview", "概览")} description={t("The last 30 days of the gateway at a glance.", "网关最近 30 天的整体情况。")} />
      <ErrorNote error={status.error ?? byDay.error} />
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat icon={Activity} loading={!byDay.data && byDay.loading} label={t("Requests, 30 days", "30 天请求")} value={count(byDay.data?.total_requests ?? 0)} sub={`${t("today", "今天")} ${count(today?.requests ?? 0)}`} />
        <Stat icon={CircleDollarSign} loading={!byDay.data && byDay.loading} label={t("Cost, 30 days", "30 天费用")} value={money(byDay.data?.total_cost ?? "0")} sub={`${t("today", "今天")} ${money(today?.cost ?? "0")}`} />
        <Stat icon={RouteIcon} loading={!status.data && status.loading} label={t("Routes", "路由")} value={status.data?.routes ?? "—"} sub={t(`${providers.data?.length ?? 0} providers`, `${providers.data?.length ?? 0} 个供应商`)} />
        <Stat
          icon={HeartPulse}
          loading={!status.data && status.loading}
          label={t("Health", "健康")}
          value={status.data ? (status.data.problems.length + off.length === 0 ? t("Good", "正常") : status.data.problems.length + off.length) : "—"}
          sub={status.data && status.data.problems.length + off.length > 0 ? t("problems need a look", "个问题需要处理") : t("no problems", "没有问题")}
        />
      </div>

      {(status.data?.problems.length ?? 0) + off.length > 0 && (
        <Card title={t("Needs attention", "需要处理")} className="mt-4">
          <ul className="divide-y divide-line">
            {status.data?.problems.map((p) => (
              <li key={p} className="flex gap-3 px-4 py-2.5 text-copy-14">
                <Badge tone="warning">{t("config", "配置")}</Badge>
                {p}
              </li>
            ))}
            {off.map((o) => (
              <li key={o.id} className="flex flex-wrap items-center gap-3 px-4 py-2.5 text-copy-14">
                <Badge tone="danger">{t("off", "已停用")}</Badge>
                <a className="text-accent-ink hover:underline" href="#/providers">
                  {o.what}
                </a>
                <span className="text-muted">
                  {o.reason}
                  {o.by ? ` · ${o.by === "auto" ? t("turned off by weir", "由 weir 自动停用") : t("turned off by an admin", "由管理员停用")}` : ""}
                </span>
              </li>
            ))}
          </ul>
        </Card>
      )}

      <Card title={t("Cost per day", "每日费用")} className="mt-4">
        <div className="p-4">
          <Bars points={fillDays(from, utcDay(0), days, (d, v) => `${d} · ${money(v)}`)} empty={t("No priced requests yet.", "还没有计费请求。")} />
        </div>
      </Card>

      <div className="mt-4 grid gap-4 lg:grid-cols-2">
        <Card title={t("Busiest routes", "最忙的路由")}>
          <Table rows={(byRoute.data?.rows ?? []).slice(0, 8)} loading={byRoute.loading} columns={routeColumns} rowKey={(r) => r.group} empty={t("No requests yet.", "还没有请求。")} />
        </Card>
        <Card title={t("Budgets and allowances", "预算与额度")}>
          {tight.length === 0 && quotaLow.length === 0 ? (
            <Empty icon={CircleCheck}>{t("Every budget and allowance has room.", "所有预算和额度都还充足。")}</Empty>
          ) : (
            <ul className="divide-y divide-line">
              {tight.slice(0, 6).map(({ b, l, used, max }) => (
                <li key={b.subject + l.window} className="flex items-center justify-between gap-4 px-4 py-3">
                  <a href="#/budgets" className="text-copy-14 hover:underline">
                    {b.name ?? b.subject} <span className="text-muted">· {l.window}</span>
                  </a>
                  <Meter used={used} limit={max} label={<span>{money(used)} / {money(max)}</span>} />
                </li>
              ))}
              {quotaLow.slice(0, 6).map((q) => (
                <li key={q.credential_id} className="flex items-center justify-between gap-4 px-4 py-3">
                  <a href="#/providers" className="text-copy-14 hover:underline">
                    {q.provider} <span className="text-muted">· {q.credential}</span>
                  </a>
                  {q.error ? (
                    <Badge tone="danger">{t("read failed", "读取失败")}</Badge>
                  ) : q.exhausted ? (
                    <Badge tone="danger">{t("spent", "已用尽")}</Badge>
                  ) : (
                    (q.windows ?? []).slice(0, 1).map((w) => <Meter key={w.name} used={w.used} limit={w.limit} label={<span>{w.name} · {w.resets_at ? relative(w.resets_at) : ""}</span>} />)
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
