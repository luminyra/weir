import { Activity, CircleDollarSign, Coins, RefreshCw, TriangleAlert } from "lucide-react";
import { useState } from "react";

import { api, type Summary, type UsageRecord, type UsageRow } from "../lib/api";
import { compactMoney, count, dayAfter, millis, money, percent, utcDay } from "../lib/format";
import { type T, useT } from "../lib/lang";
import { routingReason } from "../lib/routing-reasons";
import { useLoad, usePaged } from "../lib/use";
import { pivot } from "../lib/series";
import { color, days, type Row, type Series, TimeChart } from "../ui/charts";
import { Badge, Button, Card, type Column, DateInput, ErrorNote, Field, Input, Mono, PageHeader, Segmented, Select, Stat, Table, Tip, When } from "../ui/kit";

export function groupings(t: T): [string, string][] {
  return [
    ["model", t("Model", "模型")],
    ["route", t("Route", "路由")],
    ["provider", t("Provider", "供应商")],
    ["credential", t("Credential", "凭据")],
    ["member", t("Member", "成员")],
    ["key", t("Key", "密钥")],
    ["application", t("Application", "应用")],
    ["project", t("Project", "项目")],
    ["day", t("Day", "日期")],
    ["session", t("Session", "会话")],
  ];
}

export function Usage() {
  const t = useT();
  return (
    <>
      <PageHeader title={t("Usage", "用量")} description={t("Requests, tokens and cost from the usage log. Days are UTC.", "来自用量日志的请求数、token 和费用，按 UTC 日期统计。")} />
      <UsageView path="/weir/v1/admin/usage" groups={groupings(t)} />
      <div className="h-6" />
      <RecentRequests />
    </>
  );
}

// UsageView summarizes usage over a range, by one dimension, with charts
// of it per day. The self-service page reuses it with the member's path.
export function UsageView({ path, groups }: { path: string; groups: [string, string][] }) {
  const t = useT();
  const [from, setFrom] = useState(() => utcDay(29));
  const [to, setTo] = useState(() => utcDay(0));
  const [by, setBy] = useState(groups[0][0]);
  const [measure, setMeasure] = useState<Measure>("requests");
  const range = { from, to: dayAfter(to) };
  const split = by !== "day";
  const summary = useLoad(() => api.get<Summary>(path, { ...range, by }), [path, from, to, by]);
  const daily = useLoad(() => api.get<Summary>(path, { ...range, by: "day", split: split ? by : undefined }), [path, from, to, by]);
  const rows = summary.data?.rows ?? [];
  const xs = days(from, to);
  const sum = (f: (r: UsageRow) => number) => rows.reduce((n, r) => n + f(r), 0);
  const tokens = sum(tokensOf);
  const errors = sum((r) => r.errors);
  const loading = !summary.data && summary.loading;
  const measures = measuresOf(t);
  const m = measures[measure];

  // The stacked chart: per day, one series per busiest value of the
  // grouping, or the day's total when grouping by day.
  const dayRows = daily.data?.rows ?? [];
  let stack: { data: Row[]; series: Series[] };
  if (split) {
    const p = pivot(dayRows, xs, m.of, 5);
    stack = {
      data: p.rows,
      series: [...p.keys.map((k, i) => ({ ...k, color: color(i) })), ...(p.other ? [{ key: "other", label: t("Other", "其他"), color: color(-1) }] : [])],
    };
  } else {
    const at = new Map(dayRows.map((r) => [r.group, r]));
    stack = { data: xs.map((x) => ({ x, total: at.has(x) ? m.of(at.get(x)!) : 0 })), series: [{ key: "total", label: m.label, color: color(0) }] };
  }

  // Tokens per day by kind, summed over the split.
  const tokenDays = new Map<string, Row>(xs.map((x) => [x, { x, input: 0, cacheRead: 0, cacheWrite: 0, output: 0 }]));
  for (const r of dayRows) {
    const d = tokenDays.get(r.group);
    if (!d) continue;
    d.input = Number(d.input) + r.input_tokens;
    d.cacheRead = Number(d.cacheRead) + r.cache_read_tokens;
    d.cacheWrite = Number(d.cacheWrite) + r.cache_write_tokens;
    d.output = Number(d.output) + r.output_tokens;
  }

  const totalCost = Number(summary.data?.total_cost ?? 0);
  const columns: Column<UsageRow>[] = [
    { head: groups.find(([k]) => k === by)?.[1] ?? by, cell: (r) => (r.name ? <Tip content={r.group}>{r.name}</Tip> : <Mono>{r.group || "—"}</Mono>) },
    { head: t("Requests", "请求"), align: "right", cell: (r) => count(r.requests) },
    { head: t("Errors", "错误"), align: "right", cell: (r) => (r.errors ? <span className="text-danger">{count(r.errors)}</span> : <span className="text-muted">0</span>) },
    { head: t("Input", "输入"), align: "right", cell: (r) => count(r.input_tokens) },
    { head: t("Cache read", "缓存读取"), align: "right", cell: (r) => count(r.cache_read_tokens) },
    { head: t("Cache write", "缓存写入"), align: "right", cell: (r) => count(r.cache_write_tokens) },
    { head: t("Output", "输出"), align: "right", cell: (r) => count(r.output_tokens) },
    { head: t("Median", "中位耗时"), align: "right", cell: (r) => millis(r.duration_p50_ms) },
    {
      head: t("Cost", "费用"),
      align: "right",
      cell: (r) => (
        <span className="inline-flex items-center justify-end gap-2">
          <span className="hidden h-1 w-12 overflow-hidden rounded-full bg-neutral-200 sm:inline-block" aria-hidden="true">
            <span className="block h-full rounded-full bg-accent" style={{ width: `${totalCost ? (Number(r.cost) / totalCost) * 100 : 0}%` }} />
          </span>
          {money(r.cost)}
        </span>
      ),
    },
  ];

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-end gap-3">
        <div className="w-44">
          <Field label={t("From", "开始")}>
            <DateInput value={from} max={to} onValueChange={(d) => d && setFrom(d)} />
          </Field>
        </div>
        <div className="w-44">
          <Field label={t("To", "结束")}>
            <DateInput value={to} min={from} onValueChange={(d) => d && setTo(d)} />
          </Field>
        </div>
        <div className="w-44">
          <Field label={t("Group by", "分组")}>
            <Select value={by} onValueChange={(v) => setBy(v)} options={groups} />
          </Field>
        </div>
      </div>
      <ErrorNote error={summary.error ?? daily.error} />
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Stat icon={Activity} loading={loading} label={t("Requests", "请求")} value={count(summary.data?.total_requests ?? 0)} />
        <Stat icon={CircleDollarSign} loading={loading} label={t("Cost", "费用")} value={money(summary.data?.total_cost ?? "0")} />
        <Stat icon={Coins} loading={loading} label={t("Tokens", "Token")} value={count(tokens)} sub={tokens ? t(`${percent(sum((r) => r.cache_read_tokens), tokens)} from cache`, `${percent(sum((r) => r.cache_read_tokens), tokens)} 来自缓存`) : undefined} />
        <Stat icon={TriangleAlert} loading={loading} label={t("Errors", "错误")} value={count(errors)} sub={percent(errors, summary.data?.total_requests ?? 0)} />
      </div>
      <Card
        title={split ? t(`Per day by ${groups.find(([k]) => k === by)?.[1].toLowerCase()}`, `每日${groups.find(([k]) => k === by)?.[1]}分布`) : t("Per day", "每日")}
        actions={<Segmented aria-label={t("Measure", "指标")} value={measure} onValueChange={setMeasure} options={(Object.keys(measures) as Measure[]).map((k) => [k, measures[k].label])} />}
      >
        <div className="p-4">
          <TimeChart data={stack.data} series={stack.series} kind="bar" loading={!daily.data && daily.loading} format={m.format} height={240} empty={t("No requests in this range.", "这段时间没有请求。")} />
        </div>
      </Card>
      <Card title={t("Tokens per day", "每日 token")}>
        <div className="p-4">
          <TimeChart
            data={[...tokenDays.values()]}
            kind="area"
            stacked
            loading={!daily.data && daily.loading}
            series={[
              { key: "input", label: t("Input", "输入"), color: color(0) },
              { key: "cacheRead", label: t("Cache read", "缓存读取"), color: color(1) },
              { key: "cacheWrite", label: t("Cache write", "缓存写入"), color: color(2) },
              { key: "output", label: t("Output", "输出"), color: color(3) },
            ]}
            format={(v) => count(v)}
            height={200}
            empty={t("No tokens in this range.", "这段时间没有 token。")}
          />
        </div>
      </Card>
      <Card>
        <Table rows={rows} loading={summary.loading} columns={columns} rowKey={(r) => r.group} empty={t("No requests in this range.", "这段时间没有请求。")} />
      </Card>
    </div>
  );
}

type Measure = "requests" | "cost" | "tokens";

function tokensOf(r: UsageRow): number {
  return r.input_tokens + r.cache_read_tokens + r.cache_write_tokens + r.output_tokens;
}

function measuresOf(t: T): Record<Measure, { label: string; of: (r: UsageRow) => number; format: (v: number) => string }> {
  return {
    requests: { label: t("Requests", "请求"), of: (r) => r.requests, format: (v) => count(v) },
    cost: { label: t("Cost", "费用"), of: (r) => Number(r.cost), format: compactMoney },
    tokens: { label: t("Tokens", "Token"), of: tokensOf, format: (v) => count(v) },
  };
}

function RecentRequests() {
  const t = useT();
  const [session, setSession] = useState("");
  const list = usePaged<UsageRecord>("/weir/v1/admin/usage/recent", "requests", { session });
  const columns: Column<UsageRecord>[] = [
    { head: t("Time", "时间"), cell: (r) => <When value={r.created_at} /> },
    { head: t("Route", "路由"), cell: (r) => <span className="whitespace-nowrap"><Mono>{r.route ?? "—"}</Mono></span> },
    {
      head: t("Served by", "实际服务"),
      cell: (r) => (
        <span className="flex flex-col whitespace-nowrap leading-tight">
          <Mono>{r.upstream_model || "—"}</Mono>
          <span className="text-label-12 text-muted">{[r.provider, r.credential].filter(Boolean).join(" · ")}</span>
        </span>
      ),
    },
    { head: t("Status", "状态"), cell: (r) => <Badge tone={r.status >= 400 ? "danger" : "success"}>{r.error_kind ? `${r.status} ${routingReason(r.error_kind, t)}` : r.status}</Badge> },
    { head: t("Tokens in/out", "Token 输入/输出"), align: "right", cell: (r) => <span className="whitespace-nowrap">{count(r.input_tokens + r.cache_read_tokens)} / {count(r.output_tokens)}</span> },
    { head: t("First token", "首 token"), align: "right", cell: (r) => millis(r.ttft_ms) },
    { head: t("Duration", "耗时"), align: "right", cell: (r) => millis(r.duration_ms) },
    { head: t("Cost", "费用"), align: "right", cell: (r) => (r.unpriced ? <Badge tone="warning">{t("unpriced", "未定价")}</Badge> : money(r.cost)) },
  ];
  return (
    <Card
      title={t("Recent requests", "最近请求")}
      actions={
        <>
          <div className="w-44">
            <Input compact placeholder={t("Filter by session", "按会话筛选")} value={session} onChange={(e) => setSession(e.target.value)} />
          </div>
          <Button small icon={RefreshCw} onClick={list.reload}>
            {t("Refresh", "刷新")}
          </Button>
        </>
      }
    >
      <ErrorNote error={list.error} />
      <Table rows={list.items} loading={list.loading} columns={columns} rowKey={(r) => r.id} empty={t("No requests yet.", "还没有请求。")} />
      {list.more && (
        <div className="border-t border-line p-3 text-center">
          <Button small busy={list.loading} onClick={list.more}>
            {t("Load more", "加载更多")}
          </Button>
        </div>
      )}
    </Card>
  );
}
