import { DataTableColumnHeader } from "@luminyra/console/data-table/column-header";
import { BarList } from "@luminyra/console/charts/bar-list";
import { Metric } from "@luminyra/console/charts/metric";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { columns } from "@luminyra/console/lib/table";
import { Figures, Section } from "@luminyra/console/section";
import { MemberAvatar } from "@luminyra/console/member-avatar";
import { Segmented } from "@luminyra/console/segmented";
import { type Option, SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { Field, FieldLabel } from "@luminyra/console/ui/field";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@luminyra/console/ui/tabs";
import { Hint } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Activity, CircleDollarSign, Coins, Download, TriangleAlert, X } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";

import { Labelled, ModelMark, ProviderMark } from "@/components/brand";
import { color } from "@luminyra/console/lib/chart-colors";
import { chartHeight } from "@/components/charts/height";
import { type Row, type Series, TimeChart } from "@luminyra/console/charts/time-chart";
import { DateRangePicker } from "@luminyra/console/date-picker";
import { api, type Summary, type UsageRow } from "@/lib/api";
import { csv, download } from "@/lib/csv";
import { compactMoney, count, dayAfter, days, millis, money, percent, utcDay, shortDay } from "@/lib/format";
import { qk } from "@/lib/query-keys";
import { before, pivot } from "@/lib/series";

export type Grouping = "model" | "route" | "provider" | "credential" | "member" | "key" | "application" | "project" | "day" | "session";

export const groupings: Grouping[] = ["model", "route", "provider", "credential", "member", "key", "application", "project", "day", "session"];

type Measure = "requests" | "cost" | "tokens";

function tokensOf(r: UsageRow): number {
  return r.input_tokens + r.cache_read_tokens + r.cache_write_tokens + r.output_tokens + (r.image_tokens ?? 0);
}

const measures: Record<Measure, { of: (r: UsageRow) => number; format: (v: number) => string }> = {
  requests: { of: (r) => r.requests, format: (v) => count(v) },
  cost: { of: (r) => Number(r.cost), format: compactMoney },
  tokens: { of: tokensOf, format: (v) => count(v) },
};

export interface UsageFilter {
  from?: string;
  to?: string;
  by?: string;
  // member, application and project narrow the usage to one of each.
  member?: string;
  application?: string;
  project?: string;
  // view is the tab, where there are tabs; none is the breakdown.
  view?: "trends" | "requests";
}

// Views are the tabs beside the breakdown, for who may see them.
export interface Views {
  trends: (p: { from: string; to: string; scope: Record<string, string> }) => ReactNode;
  requests: (p: { scope: Record<string, string> }) => ReactNode;
}

// The groupings whose rows open that one's usage.
const drillable = ["member", "application", "project"] as const;
type Drill = (typeof drillable)[number];
const isDrill = (g: string): g is Drill => (drillable as readonly string[]).includes(g);

// UsageView summarizes usage over a range, by one dimension, with charts
// of it per day. The account page reuses it with the member's own path.
// The filter lives in the page's URL, and so does the tab where views adds some.
export function UsageView({ path, groups, filter, onFilter, drill, names, views }: { path: string; groups: Grouping[]; filter: UsageFilter; onFilter: (f: UsageFilter) => void; drill?: boolean; names?: (kind: Drill, id: string) => string | undefined; views?: Views }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const from = filter.from ?? utcDay(29);
  const to = filter.to ?? utcDay(0);
  const [measure, setMeasure] = useState<Measure>("requests");
  // The usage log filters by member and application, not by project.
  const sampleScope = Object.fromEntries((["member", "application"] as const).filter((d) => filter[d]).map((d) => [d, filter[d] as string]));
  const scope = Object.fromEntries(drillable.filter((d) => filter[d]).map((d) => [d, filter[d] as string]));
  // Narrowed to one, grouping by it again would show one row: group by model.
  const by0 = groups.find((g) => g === filter.by) ?? groups[0];
  const by = isDrill(by0) && scope[by0] ? "model" : by0;
  const range = { from, to: dayAfter(to), ...scope };
  const split = by !== "day";
  const view = views ? (filter.view ?? "breakdown") : "breakdown";
  const summary = useQuery({ queryKey: qk.usage(path, { ...range, by }), queryFn: () => api.get<Summary>(path, { ...range, by }) });
  const daily = useQuery({ queryKey: qk.usage(path, { ...range, by: "day", split: split ? by : "" }), queryFn: () => api.get<Summary>(path, { ...range, by: "day", split: split ? by : undefined }) });
  const past = before(from, to);
  const then = useQuery({ queryKey: qk.usage(path, { ...scope, from: past.from, to: dayAfter(past.to), by: "day" }), queryFn: () => api.get<Summary>(path, { ...scope, from: past.from, to: dayAfter(past.to), by: "day" }) });
  const rows = summary.data?.rows ?? [];
  const xs = days(from, to);
  const sum = (f: (r: UsageRow) => number) => rows.reduce((n, r) => n + f(r), 0);
  const tokens = sum(tokensOf);
  const errors = sum((r) => r.errors);
  const m = measures[measure];
  const ranked = [...rows].filter((r) => m.of(r) > 0).sort((a, b) => m.of(b) - m.of(a));
  const byLabel = t(`usage.by.${by}`);

  // The stacked chart: per day, one series per busiest value of the
  // grouping, or the day's total when grouping by day.
  const dayRows = daily.data?.rows ?? [];
  let stack: { data: Row[]; series: Series[] };
  if (split) {
    const p = pivot(dayRows, xs, m.of, 5);
    stack = {
      data: p.rows,
      series: [...p.keys.map((k, i) => ({ ...k, color: color(i) })), ...(p.other ? [{ key: "other", label: t("common.other"), color: color(-1) }] : [])],
    };
  } else {
    const at = new Map(dayRows.map((r) => [r.group, r]));
    stack = { data: xs.map((x) => ({ x, total: at.has(x) ? m.of(at.get(x)!) : 0 })), series: [{ key: "total", label: t(`usage.measure.${measure}`), color: color(0) }] };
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

  // Each figure day by day, and what it was over as many days before.
  const requests = summary.data?.total_requests ?? 0;
  const trend = (of: (r: UsageRow) => number, format: (v: number) => string) => {
    const at = new Map<string, number>();
    for (const r of dayRows) at.set(r.group, (at.get(r.group) ?? 0) + of(r));
    return { values: xs.map((x) => at.get(x) ?? 0), label: (i: number) => t("overview.dayValue", { day: shortDay(xs[i]), value: format(at.get(xs[i]) ?? 0) }) };
  };
  const was = (of: (r: UsageRow) => number) => (then.data?.total_requests ? then.data.rows.reduce((n, r) => n + of(r), 0) : undefined);

  const totalCost = Number(summary.data?.total_cost ?? 0);
  const col = columns<UsageRow>();
  const number = (key: "requests" | "input_tokens" | "cache_read_tokens" | "cache_write_tokens" | "output_tokens", title: string, className?: string) =>
    col.accessor(key, { header: ({ column }) => <DataTableColumnHeader column={column} title={title} />, cell: ({ getValue }) => count(getValue()), meta: { align: "right", className } });
  const tableColumns = col.columns([
    col.accessor((r) => r.name || r.group, {
      id: "group",
      header: ({ column }) => <DataTableColumnHeader column={column} title={byLabel} />,
      cell: ({ row: { original: r } }) => isDrill(by) && r.group && drill ? (
        <button type="button" className="text-left font-medium text-link" onClick={() => onFilter({ ...filter, [by]: r.group, by: "model" })}>
          {r.name || r.group}
        </button>
      ) : (r.name ? <Hint content={r.group}>{r.name}</Hint> : by === "key" || by === "session" ? <code className="font-mono text-xs">{r.group || "—"}</code> : by === "model" && r.group ? <Labelled mark={<ModelMark model={r.group} size="sm" />} className="font-medium">{r.group}</Labelled> : by === "provider" && r.group ? <Labelled mark={<ProviderMark provider={r.group} size="sm" />} className="font-medium">{r.group}</Labelled> : <span className="font-medium">{r.group || "—"}</span>),
    }),
    number("requests", t("common.requests")),
    col.accessor("errors", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("usage.failed")} />,
      cell: ({ getValue }) => (getValue() ? <span className="text-destructive">{count(getValue())}</span> : <span className="text-muted-foreground">0</span>),
      meta: { align: "right" },
    }),
    number("input_tokens", t("usage.input")),
    number("cache_read_tokens", t("usage.cacheRead"), "@max-[62rem]/table:hidden"),
    number("cache_write_tokens", t("usage.cacheWrite"), "@max-[62rem]/table:hidden"),
    number("output_tokens", t("usage.output")),
    ...(rows.some((r) => r.output_images) ? [col.accessor((r) => r.output_images ?? 0, { id: "images", header: ({ column }) => <DataTableColumnHeader column={column} title={t("usage.images")} />, cell: ({ getValue }) => count(getValue()), meta: { align: "right" } })] : []),
    col.accessor("duration_p50_ms", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("usage.median")} />, cell: ({ getValue }) => millis(getValue()), meta: { align: "right", className: "@max-3xl/table:hidden" } }),
    col.accessor((r) => Number(r.cost), {
      id: "cost",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.cost")} />,
      cell: ({ row: { original: r } }) => (
        <span className="inline-flex items-center justify-end gap-2">
          <span className="hidden h-1 w-12 overflow-hidden rounded-full bg-muted sm:inline-block @max-3xl/table:hidden" aria-hidden="true">
            <span className="block h-full w-(--share) rounded-full bg-(--chart-solo)" style={{ "--share": `${totalCost ? (Number(r.cost) / totalCost) * 100 : 0}%` } as React.CSSProperties} />
          </span>
          {money(r.cost)}
        </span>
      ),
      meta: { align: "right" },
    }),
  ]);
  const exportCSV = () =>
    download(
      `weir-usage-${by}-${from}-${to}.csv`,
      csv(
        [by, "requests", "errors", "input_tokens", "cache_read_tokens", "cache_write_tokens", "output_tokens", "image_tokens", "output_images", "duration_p50_ms", "cost_usd"],
        rows.map((r) => [r.name || r.group, r.requests, r.errors, r.input_tokens, r.cache_read_tokens, r.cache_write_tokens, r.output_tokens, r.image_tokens ?? 0, r.output_images ?? 0, r.duration_p50_ms, r.cost]),
      ),
    );
  const groupItems: Option[] = groups.filter((g) => !scope[g]).map((g) => ({ value: g, label: t(`usage.by.${g}`) }));

  const breakdown = (
    <>
      <Section
        title={split ? t("usage.perDayBy", { by: byLabel.toLocaleLowerCase() }) : t("usage.perDay")}
        action={
<Segmented label={t("usage.measureLabel")} value={measure} onChange={setMeasure} items={(Object.keys(measures) as Measure[]).map((k) => ({ value: k, label: t(`usage.measure.${k}`) }))} />
        }
      >
        <TimeChart data={stack.data} series={stack.series} kind="bar" loading={daily.isPending} format={m.format} height={chartHeight} empty={t("usage.noRequests")} />
      </Section>
      {split && ranked.length > 1 && (
        <Section title={t("usage.ranking", { by: byLabel.toLocaleLowerCase(), measure: t(`usage.measure.${measure}`) })} description={isDrill(by) && drill ? t("usage.rankingNote") : undefined}>
          <BarList
            label={t("usage.ranking", { by: byLabel.toLocaleLowerCase(), measure: t(`usage.measure.${measure}`) })}
            format={m.format}
            total={sum(m.of)}
            items={ranked.slice(0, 8).map((r) => {
              const name = r.name || r.group || "—";
              return {
                key: r.group,
                name,
                label: name,
                icon: by === "model" ? <ModelMark model={r.group} size="xs" tile /> : by === "provider" ? <ProviderMark provider={r.group} size="xs" tile /> : by === "member" ? <MemberAvatar name={name} size="sm" /> : undefined,
                value: m.of(r),
                ...(r.group && drill && isDrill(by) ? { onOpen: () => onFilter({ ...filter, [by]: r.group, by: "model" }) } : by === "route" && r.group && drill ? { onOpen: () => void navigate({ to: "/routes/$name", params: { name: r.group } }) } : by === "provider" && r.group && drill ? { onOpen: () => void navigate({ to: "/providers/$name", params: { name: r.group } }) } : {}),
              };
            })}
          />
        </Section>
      )}
      <Section title={t("usage.tokensPerDay")}>
        <TimeChart
          data={[...tokenDays.values()]}
          kind="area"
          stacked
          loading={daily.isPending}
          series={[
            { key: "input", label: t("usage.input"), color: color(0) },
            { key: "cacheRead", label: t("usage.cacheRead"), color: color(1) },
            { key: "cacheWrite", label: t("usage.cacheWrite"), color: color(2) },
            { key: "output", label: t("usage.output"), color: color(3) },
          ]}
          format={(v) => count(v)}
          height={chartHeight}
          empty={t("usage.noTokens")}
        />
      </Section>
      <Card className="py-0">
        <DataTable key={by} columns={tableColumns} data={rows} rowId={(r) => r.group} loading={summary.isPending} search={t("common.search")} sorting={[{ id: "requests", desc: true }]} toolbar={<Button size="sm" variant="quiet" className="ml-auto" onClick={exportCSV}><Download />{t("common.export")}</Button>} empty={t("usage.noRequests")} />
      </Card>
    </>
  );

  return (
    <div className="flex flex-col gap-5">
      <div className="flex flex-wrap items-end gap-3">
        <Field className="w-auto">
          <FieldLabel htmlFor="usage-range">{t("usage.range")}</FieldLabel>
          <DateRangePicker id="usage-range" className="w-68" from={from} to={to} max={utcDay(0)} onChange={(f, l) => onFilter({ ...filter, from: f, to: l })} />
        </Field>
        {view === "breakdown" && (
          <Field className="w-44">
            <FieldLabel htmlFor="usage-by">{t("usage.groupBy")}</FieldLabel>
            <SelectDropdown id="usage-by" items={groupItems} value={by} onChange={(v) => onFilter({ ...filter, by: v })} />
          </Field>
        )}
        {Object.keys(scope).length > 0 && (
          <div className="flex flex-wrap items-center gap-2">
            {(Object.keys(scope) as Drill[]).map((d) => (
              <span key={d} className="inline-flex h-10 items-center gap-1.5 rounded-lg bg-brand-wash pr-1.5 pl-3 text-sm">
                <span className="text-muted-foreground">{t(`usage.by.${d}`)}</span>
                <span className="font-medium">{names?.(d, scope[d]) ?? scope[d]}</span>
                <button type="button" aria-label={t("usage.clearFilter")} className="grid size-7 place-items-center rounded-md text-muted-foreground hover:bg-background hover:text-foreground" onClick={() => onFilter({ ...filter, [d]: undefined, by: d })}>
                  <X className="size-4" />
                </button>
              </span>
            ))}
          </div>
        )}
      </div>
      <ErrorAlert error={summary.error ?? daily.error} />
      <Figures>
        <Metric icon={Activity} loading={summary.isPending} label={t("common.requests")} value={count(requests)} {...(requests ? { change: { now: requests, before: was((r) => r.requests), good: "none", days: past.days }, trend: trend((r) => r.requests, count) } : {})} />
        <Metric icon={CircleDollarSign} loading={summary.isPending} label={t("common.cost")} value={money(summary.data?.total_cost ?? "0")} {...(requests ? { change: { now: Number(summary.data?.total_cost ?? 0), before: was((r) => Number(r.cost)), good: "none", days: past.days }, trend: trend((r) => Number(r.cost), money) } : {})} />
        <Metric icon={Coins} loading={summary.isPending} label={t("usage.measure.tokens")} value={count(tokens)} {...(tokens ? { change: { now: tokens, before: was(tokensOf), good: "none", days: past.days }, trend: trend(tokensOf, count) } : {})} />
        <Metric
          icon={TriangleAlert}
          loading={summary.isPending}
          label={t("overview.failedFigure")}
          value={percent(errors, requests)}
          tone={errors / Math.max(1, requests) >= 0.05 ? "alert" : undefined}
          {...(requests ? { change: { now: errors / requests, before: then.data?.total_requests ? then.data.rows.reduce((n, r) => n + r.errors, 0) / then.data.total_requests : undefined, good: "down", days: past.days, points: true }, trend: trend((r) => r.errors, (v) => t("usage.failedCount", { value: count(v) })) } : {})}
        />
      </Figures>
      {views ? (
        <Tabs value={view} onValueChange={(v) => onFilter({ ...filter, view: v === "breakdown" ? undefined : (v as UsageFilter["view"]) })}>
          <TabsList>
            <TabsTrigger value="breakdown">{t("usage.views.breakdown")}</TabsTrigger>
            <TabsTrigger value="trends">{t("usage.views.trends")}</TabsTrigger>
            <TabsTrigger value="requests">{t("usage.views.requests")}</TabsTrigger>
          </TabsList>
          <TabsContent value="breakdown" className="mt-3 flex flex-col gap-5">{breakdown}</TabsContent>
          <TabsContent value="trends" className="mt-3 flex flex-col gap-5">{views.trends({ from, to, scope })}</TabsContent>
          <TabsContent value="requests" className="mt-3 flex flex-col gap-5">{views.requests({ scope: sampleScope })}</TabsContent>
        </Tabs>
      ) : (
        breakdown
      )}
    </div>
  );
}
