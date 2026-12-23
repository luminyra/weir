import { ErrorAlert } from "@luminyra/console/error-alert";
import { Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { ModelMark, ProviderMark } from "@/components/brand";
import { color } from "@luminyra/console/lib/chart-colors";
import { Columns } from "@/components/charts/columns";
import { Donut, type Slice } from "@luminyra/console/charts/donut";
import { Heatmap } from "@/components/charts/heatmap";
import { chartHeight } from "@/components/charts/height";
import { type Row, TimeChart } from "@luminyra/console/charts/time-chart";
import type { UsageRow } from "@/lib/api";
import { count, money, percent } from "@/lib/format";
import { binLabel, cacheShare, durationBins, failures, heat, histogram, top } from "@/lib/insights";
import { usageQuery, usageSampleQuery } from "@/lib/queries";
import { useReason } from "@/lib/reasons";

// The insight panels each fit one card of a two-column grid: a fixed
// chart height (chartHeight for series over days, 200 otherwise), so cards
// side by side line up whatever their data.

type Range = { from: string; to: string } & Record<string, string>;

// CostShare is the spend of the range split by provider or by model, as a
// ring: the five largest and the rest as "other".
export function CostShare({ range }: { range: Range }) {
  const { t } = useTranslation();
  const [by, setBy] = useState<"provider" | "model">("provider");
  const q = useQuery(usageQuery({ ...range, by }));
  const rows = (q.data?.rows ?? []).filter((r) => Number(r.cost) > 0);
  const other = t("common.other");
  const parts = top(rows.map((r) => ({ group: r.group, label: r.name || r.group || "—", value: Number(r.cost) })), 6, (value) => ({ group: "", label: other, value }));
  const slices: Slice[] = parts.map((p, i) => {
    const rest = rows.length > 6 && i === parts.length - 1;
    const mark = rest || !p.group ? undefined : by === "model" ? <ModelMark model={p.group} size="xs" /> : <ProviderMark provider={p.group} size="xs" />;
    return { key: `s${i}`, label: p.label, value: p.value, mark, color: rest ? color(-1) : color(i) };
  });
  return (
    <Section
      title={t("insights.costShare")}
      description={t("insights.costShareNote")}
      action={<Segmented label={t("insights.costShare")} value={by} onChange={setBy} items={[{ value: "provider", label: t("usage.by.provider") }, { value: "model", label: t("usage.by.model") }]} />}
    >
      {q.error ? <ErrorAlert error={q.error} /> : q.isPending ? <Skeleton className="h-44 w-full" /> : <Donut slices={slices} format={money} total={t("insights.total")} empty={t("overview.noPriced")} />}
    </Section>
  );
}

// CacheTrend is the share of input read from the prompt cache, per day:
// how much the cache saves.
export function CacheTrend({ days, loading }: { days: { x: string; row?: UsageRow }[]; loading?: boolean }) {
  const { t } = useTranslation();
  const data: Row[] = days.map(({ x, row }) => ({ x, share: Math.round((cacheShare(row?.input_tokens ?? 0, row?.cache_read_tokens ?? 0) ?? 0) * 1000) / 10 }));
  const all = days.reduce((a, d) => [a[0] + (d.row?.input_tokens ?? 0), a[1] + (d.row?.cache_read_tokens ?? 0)], [0, 0]);
  return (
    <Section title={t("insights.cacheHits")} description={t("insights.cacheHitsNote", { share: percent(all[1], all[0] + all[1]) })}>
      <TimeChart data={data} loading={loading} kind="area" series={[{ key: "share", label: t("insights.cacheShare"), color: color(1) }]} format={(v) => `${v}%`} height={chartHeight} empty={t("overview.noRequests")} />
    </Section>
  );
}

// Activity is when requests come: weekday by hour, from the latest ones.
export function Activity({ path, scope }: { path: string; scope?: Record<string, string> }) {
  const { t } = useTranslation();
  const q = useQuery(usageSampleQuery(path, scope));
  return (
    <Section title={t("insights.activity")} description={t("insights.sampleNote", { count: q.data?.length ?? 0 })}>
      {q.error ? <ErrorAlert error={q.error} /> : q.isPending ? <Skeleton className="h-48 w-full" /> : <Heatmap grid={heat(q.data ?? [])} empty={t("overview.noRequests")} />}
    </Section>
  );
}

// Latency is how long the latest successful requests took, end to end or
// to their first token, in bins: the tail the median hides.
export function Latency({ path, scope }: { path: string; scope?: Record<string, string> }) {
  const { t } = useTranslation();
  const [of, setOf] = useState<"duration" | "ttft">("duration");
  const q = useQuery(usageSampleQuery(path, scope));
  const ok = (q.data ?? []).filter((r) => r.status < 400 && !r.error_kind);
  const bins = histogram(ok.map((r) => (of === "duration" ? r.duration_ms : (r.ttft_ms ?? 0))));
  return (
    <Section
      title={t("insights.latency")}
      description={t("insights.latencyNote", { count: ok.length })}
      action={<Segmented label={t("insights.latency")} value={of} onChange={setOf} items={[{ value: "duration", label: t("insights.duration") }, { value: "ttft", label: t("insights.ttft") }]} />}
    >
      {q.error ? <ErrorAlert error={q.error} /> : q.isPending ? <Skeleton className="h-48 w-full" /> : <Columns data={bins.map((value, i) => ({ label: binLabel(durationBins, i), value }))} label={t("common.requests")} format={(v) => count(v)} empty={t("overview.noSuccessful")} />}
    </Section>
  );
}

// Failures is why the latest requests failed, by error kind: the six
// commonest, the rest as other. Failures are the maple's alone.
export function Failures({ path, scope }: { path: string; scope?: Record<string, string> }) {
  const { t } = useTranslation();
  const reason = useReason();
  const q = useQuery(usageSampleQuery(path, scope));
  const all = q.data ?? [];
  const f = top(failures(all).map((x) => ({ label: /^\d+$/.test(x.kind) ? t("insights.status", { status: x.kind }) : reason(x.kind), value: x.count })), 6, (value) => ({ label: t("common.other"), value }));
  const failed = f.reduce((s, x) => s + x.value, 0);
  return (
    <Section title={t("insights.failures")} description={t("insights.failuresNote", { count: all.length, share: percent(failed, all.length) })}>
      {q.error ? <ErrorAlert error={q.error} /> : q.isPending ? <Skeleton className="h-48 w-full" /> : <Columns data={f} label={t("insights.failed")} format={(v) => count(v)} color="var(--destructive)" empty={t("overview.noFailures")} />}
    </Section>
  );
}
