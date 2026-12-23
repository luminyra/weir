import { ErrorAlert } from "@luminyra/console/error-alert";
import { Section } from "@luminyra/console/section";
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { color } from "@luminyra/console/lib/chart-colors";
import { chartHeight } from "@/components/charts/height";
import { type Row, TimeChart } from "@luminyra/console/charts/time-chart";
import { CacheTrend, CostShare } from "@/features/insights/panels";
import { compactMoney, count, dayAfter, days, millis, shortDay, utcDay } from "@/lib/format";
import { usageQuery } from "@/lib/queries";
import { unusual } from "@/lib/series";

// Trends is how a range went day by day: what succeeded and failed, what it
// cost and to whom, how long it took and what the cache saved. scope narrows
// it to a member, an application or a project.
export function Trends({ from, to, scope }: { from: string; to: string; scope: Record<string, string> }) {
  const { t } = useTranslation();
  const range = { from, to: dayAfter(to), ...scope };
  const byDay = useQuery(usageQuery({ ...range, by: "day" }));
  const xs = days(from, to);
  const at = new Map((byDay.data?.rows ?? []).map((r) => [r.group, r]));
  const daily: Row[] = byDay.isPending
    ? []
    : xs.map((x) => {
        const r = at.get(x);
        return { x, ok: (r?.requests ?? 0) - (r?.errors ?? 0), errors: r?.errors ?? 0, cost: Number(r?.cost ?? 0), p50: r?.duration_p50_ms ?? 0, p95: r?.duration_p95_ms ?? 0, ttft: r?.ttft_p50_ms ?? 0 };
      });
  const loading = byDay.isPending;
  const high = unusual(daily.map((d) => Number(d.cost)));
  const anyHigh = daily.some((d) => Number(d.cost) > high);
  if (byDay.error) return <ErrorAlert error={byDay.error} />;
  return (
    <div className="paired grid gap-5 lg:grid-cols-2">
      <Section title={t("overview.requestsPerDay")} description={t("overview.requestsNote")}>
        <div className="flex flex-col">
          <TimeChart data={daily} loading={loading} kind="area" axis={false} syncId="requests" series={[{ key: "ok", label: t("overview.succeeded"), color: "var(--flow)" }]} format={(v) => count(v)} height={chartHeight - 84} empty={t("overview.noRequests")} />
          <p className="mt-1 pl-14 text-xs text-muted-foreground">{t("overview.failedSeries")}</p>
          <TimeChart data={daily} loading={loading} kind="bar" syncId="requests" series={[{ key: "errors", label: t("overview.failedSeries"), color: "var(--destructive)" }]} format={(v) => count(v)} height={64} empty={t("overview.noFailures")} />
        </div>
      </Section>
      <Section
        title={t("overview.costPerDay")}
        description={anyHigh ? t("overview.costNoteHigh") : t("overview.costNote")}
        action={
          <ul className="flex gap-4 text-xs text-muted-foreground">
            <li className="flex items-center gap-1.5">
              <span className="size-2.5 rounded-[3px] bg-flow" aria-hidden="true" />
              {to === utcDay(0) ? t("overview.todayName") : shortDay(to)}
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
          loading={loading}
          kind="bar"
          series={[{ key: "cost", label: t("common.cost"), color: "var(--chart-quiet)" }]}
          fill={(r, i) => (i === daily.length - 1 ? "var(--flow)" : Number(r.cost) > high ? "var(--chart-2)" : undefined)}
          format={compactMoney}
          height={chartHeight}
          empty={t("overview.noPriced")}
        />
      </Section>
      <Section title={t("overview.duration")} description={t("overview.durationNote")}>
        <TimeChart
          data={daily}
          loading={loading}
          kind="line"
          syncId="latency"
          series={[
            { key: "p50", label: t("overview.durationMedian"), color: color(0) },
            { key: "ttft", label: t("overview.ttftMedian"), color: color(2) },
          ]}
          format={millis}
          unit="ms"
          height={chartHeight}
          empty={t("overview.noSuccessful")}
        />
      </Section>
      <Section title={t("overview.durationP95")} description={t("overview.durationP95Note")}>
        <TimeChart data={daily} loading={loading} kind="line" syncId="latency" legend series={[{ key: "p95", label: t("overview.durationP95"), color: color(5), dashed: true }]} format={millis} unit="ms" height={chartHeight} empty={t("overview.noSuccessful")} />
      </Section>
      <CostShare range={range} />
      <CacheTrend loading={loading} days={xs.map((x) => ({ x, row: at.get(x) }))} />
    </div>
  );
}
