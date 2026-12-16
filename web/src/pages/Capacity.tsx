import { Cable, Hourglass, RefreshCw, Split } from "lucide-react";
import { useEffect, useState } from "react";

import { api, type CredentialCapacity, enc, type Route, type TargetStatus, type UsageRecord } from "../lib/api";
import { percent, relative, time, when } from "../lib/format";
import { useT } from "../lib/lang";
import { routingReason } from "../lib/routing-reasons";
import { listAll, useLoad } from "../lib/use";
import { BarList, color } from "../ui/charts";
import { Badge, Button, Card, type Column, Combo, ErrorNote, Meter, Mono, PageHeader, Stat, Table, Tip, When } from "../ui/kit";

export function Capacity() {
  const t = useT();
  const [route, setRoute] = useState("");
  const routes = useLoad(() => listAll<Route>("/weir/v1/admin/routes", "routes"), []);
  const capacity = useLoad(() => api.get<{ credentials: CredentialCapacity[]; as_of: string }>("/weir/v1/admin/capacity"), []);
  const targets = useLoad(async () => ({
    route,
    data: route ? await api.get<{ status: TargetStatus[]; queued?: number; queue_limit?: number }>(`/weir/v1/admin/routes/${enc(route)}/status`) : undefined,
  }), [route]);
  const activity = useLoad(async () => ({
    route,
    rows: (await api.get<{ requests: UsageRecord[] }>("/weir/v1/admin/routing/recent", { route })).requests,
  }), [route]);
  const { reload: loadCapacity } = capacity;
  const { reload: loadTargets } = targets;
  const { reload: loadActivity } = activity;
  const refreshing = capacity.loading || targets.loading || activity.loading;

  useEffect(() => {
    if (refreshing) return;
    const timer = window.setTimeout(() => {
      loadCapacity();
      loadTargets();
      loadActivity();
    }, 15_000);
    return () => window.clearTimeout(timer);
  }, [refreshing, loadCapacity, loadTargets, loadActivity]);

  const capacityColumns: Column<CredentialCapacity>[] = [
    {
      head: t("Upstream", "上游"),
      cell: (c) => <a className="text-label-14 text-accent-ink hover:underline" href={`#/providers/${enc(c.provider)}`}>{c.provider}</a>,
    },
    { head: t("Credential", "凭据"), cell: (c) => <span className="whitespace-nowrap">{c.credential || "—"}</span> },
    {
      head: t("In flight / limit", "在途 / 上限"),
      cell: (c) => c.in_flight === undefined
        ? <span className="text-muted">{t("Untracked", "未跟踪")}</span>
        : <Meter used={c.in_flight} limit={c.max_concurrency} label={<span>{c.in_flight} / {c.max_concurrency}</span>} />,
    },
    {
      head: t("State", "状态"),
      cell: (c) => c.disabled
        ? <Badge tone="danger">{t("Disabled", "已停用")}</Badge>
        : c.in_flight === undefined
          ? <Badge>{t("No gateway cap", "网关不限并发")}</Badge>
          : c.in_flight >= c.max_concurrency
            ? <Badge tone="warning">{t("Full", "并发已满")}</Badge>
            : <Badge tone="success">{t("Has capacity", "有余量")}</Badge>,
    },
  ];
  const targetColumns: Column<TargetStatus>[] = [
    { head: t("Upstream", "上游"), cell: (r) => [r.provider, r.credential].filter(Boolean).join(" / ") },
    { head: t("Model", "模型"), cell: (r) => <Mono>{r.model}</Mono> },
    { head: t("Routing status", "路由状态"), cell: (r) => r.available
      ? <Badge tone="success">{t("Eligible", "可参与调度")}</Badge>
      : <Badge tone="warning">{r.unavailable_reason ? routingReason(r.unavailable_reason, t) : t("Unavailable", "不可用")}</Badge> },
    { head: t("Wait until", "等待至"), cell: (r) => r.cooling_until ? <Tip content={time(r.cooling_until)}>{relative(r.cooling_until)}</Tip> : "—" },
  ];
  const activityColumns: Column<UsageRecord>[] = [
    { head: t("Time", "时间"), cell: (r) => <When value={r.created_at} /> },
    { head: t("Route", "路由"), cell: (r) => <Mono>{r.route || "—"}</Mono> },
    { head: t("Status", "状态"), cell: (r) => <Badge tone={r.status >= 400 ? "danger" : "success"}>{r.status} {r.error_kind && routingReason(r.error_kind, t)}</Badge> },
    {
      head: t("Skipped or retried", "跳过或重试"),
      cell: (r) => r.routing_events?.length ? (
        <ol className="grid min-w-96 gap-1.5">
          {r.routing_events.map((e, i) => (
            <li key={i} className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <Badge>{e.action === "wait" ? t("Waited", "已等待") : e.action === "retry" ? t("Retryable", "可重试") : t("Skipped", "已跳过")}</Badge>
              <span>{[e.provider, e.credential].filter(Boolean).join(" / ")}</span>
              <Mono>{e.model}</Mono>
              <span className="text-muted">{routingReason(e.reason, t)}{e.status ? ` · ${e.status}` : ""}{e.wait_ms ? ` · ${e.wait_ms} ms` : ""}</span>
            </li>
          ))}
        </ol>
      ) : <span className="text-muted">{r.attempts > 1 ? t(`${r.attempts} attempts`, `${r.attempts} 次尝试`) : "—"}</span>,
    },
    { head: t("Last selected upstream", "最后选中的上游"), cell: (r) => [r.provider, r.credential].filter(Boolean).join(" / ") || "—" },
  ];

  const tracked = (capacity.data?.credentials ?? []).filter((c) => c.in_flight !== undefined && !c.disabled);
  const inFlight = tracked.reduce((n, c) => n + (c.in_flight ?? 0), 0);
  const limit = tracked.reduce((n, c) => n + c.max_concurrency, 0);
  const full = tracked.filter((c) => (c.in_flight ?? 0) >= c.max_concurrency).length;
  const events = (activity.data?.route === route ? activity.data.rows : []).flatMap((r) => r.routing_events ?? []);
  const reasons = [...events.reduce((m, e) => m.set(e.reason, (m.get(e.reason) ?? 0) + 1), new Map<string, number>()).entries()]
    .sort((a, b) => b[1] - a[1]);
  const reasonShares = reasons.slice(0, 5).map(([k, n], i) => ({ key: k, label: routingReason(k, t), value: n, color: color(i) }));
  if (reasons.length > 5) reasonShares.push({ key: "__other", label: t("Other", "其他"), value: reasons.slice(5).reduce((n, [, v]) => n + v, 0), color: color(-1) });

  return (
    <>
      <PageHeader
        title={t("Capacity & routing", "容量与切换")}
        actions={<Button disabled={refreshing} onClick={() => { loadCapacity(); loadTargets(); loadActivity(); routes.reload(); }} icon={RefreshCw}>{t("Refresh", "刷新")}</Button>}
      />
      <ErrorNote error={capacity.error ?? routes.error ?? targets.error ?? activity.error} />
      <div className="mb-4 grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat icon={Cable} loading={!capacity.data && capacity.loading} label={t("In flight", "在途请求")} value={limit ? `${inFlight} / ${limit}` : "—"} sub={limit ? t(`${percent(inFlight, limit)} of capped capacity`, `占已设上限的 ${percent(inFlight, limit)}`) : t("No capped credentials", "没有设上限的凭据")} />
        <Stat icon={Hourglass} loading={!capacity.data && capacity.loading} label={t("Full credentials", "已满的凭据")} value={tracked.length ? `${full} / ${tracked.length}` : "—"} />
        <Stat icon={Split} loading={!activity.data && activity.loading} label={t("Routing events", "路由事件")} value={events.length} sub={t("past hour", "过去一小时")} />
        <Stat icon={RefreshCw} label={t("As of", "更新时间")} value={capacity.data?.as_of ? when(capacity.data.as_of) : "—"} sub={t("refreshes every 15 s", "每 15 秒刷新")} />
      </div>
      <Card title={t("Upstream capacity", "上游容量")}>
        <p className="px-4 py-2.5 text-copy-14 text-muted">
          {t("In-flight counts cover capped credentials across all replicas.", "在途数统计所有网关副本中设了并发上限的凭据。")}
        </p>
        <Table rows={capacity.data?.credentials ?? []} columns={capacityColumns} rowKey={(c) => c.credential_id ?? c.provider_id}
          empty={capacity.loading ? t("Loading capacity…", "正在读取容量…") : t("No credential has a concurrency limit.", "还没有设置并发上限的凭据。")} />
      </Card>
      <div className="my-4 max-w-sm">
        <Combo aria-label={t("Filter by route", "按路由筛选")} value={route} onValueChange={(v) => setRoute(v)}
          options={[["", t("All routes", "全部路由")], ...(routes.data ?? []).map((r): [string, string] => [r.name, r.name])]} />
      </div>
      {route && (
        <Card title={t("Target status", "路由目标状态")} className="mb-4">
          {targets.data?.route === route && !!targets.data.data?.queue_limit && (
            <p className="px-4 py-2.5 text-copy-14 text-muted">
              {t(`This instance's queue: ${targets.data.data.queued ?? 0} / ${targets.data.data.queue_limit}`, `当前副本排队：${targets.data.data.queued ?? 0} / ${targets.data.data.queue_limit}`)}
            </p>
          )}
          <Table rows={targets.data?.route === route ? targets.data.data?.status ?? [] : []} columns={targetColumns}
            rowKey={(r) => [r.provider, r.model, r.credential, ...(r.via ?? [])].join("/")}
            empty={targets.loading ? t("Loading targets…", "正在读取目标…") : t("No targets.", "没有路由目标。")} />
        </Card>
      )}
      {reasonShares.length > 0 && (
        <Card title={t("Why targets were passed over", "目标被跳过的原因")} className="mb-4">
          <BarList items={reasonShares} format={(v) => String(v)} />
        </Card>
      )}
      <Card title={t("Recent routing activity", "最近路由事件")}>
        <p className="px-4 py-2.5 text-copy-14 text-muted">
          {t("Waits, retries, skips and failures from the latest 500 requests in the past hour.", "查看过去一小时内最近 500 个请求中的等待、重试、跳过和失败。")}
        </p>
        <Table rows={activity.data?.route === route ? activity.data.rows : []} columns={activityColumns} rowKey={(r) => r.id}
          empty={activity.loading ? t("Loading routing activity…", "正在读取路由事件…") : t("No routing events in this window.", "这段时间没有路由事件。")} />
      </Card>
    </>
  );
}
