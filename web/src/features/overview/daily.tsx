import { useTranslation } from "react-i18next";

import { color } from "@luminyra/console/lib/chart-colors";
import { type Row, TimeChart } from "@luminyra/console/charts/time-chart";
import type { UsageRow } from "@/lib/api";
import { compactMoney, count, days } from "@/lib/format";
import { spread } from "@/lib/series";

export type DailyMeasure = "requests" | "cost" | "errors";

const measures: Record<DailyMeasure, { of: (r: UsageRow) => number; format: (v: number) => string }> = {
  requests: { of: (r) => r.requests, format: (v) => count(v) },
  cost: { of: (r) => Number(r.cost), format: compactMoney },
  errors: { of: (r) => r.errors, format: (v) => count(v) },
};

// Daily is the range day by day, in bars stacked by provider. It draws with
// Recharts, and so is a chunk of its own that the page does not wait for.
export function Daily({ rows, from, to, measure, slot }: { rows: UsageRow[]; from: string; to: string; measure: DailyMeasure; slot: Map<string, number> }) {
  const { t } = useTranslation();
  const { of, format } = measures[measure];
  const p = spread(rows, days(from, to), of, slot);
  return (
    <TimeChart
      kind="bar"
      data={p.rows as Row[]}
      series={[...p.keys.map((k, i) => ({ ...k, color: color(p.slot[i]) })), ...(p.other ? [{ key: "other", label: t("overview.otherOrNone"), color: color(-1) }] : [])]}
      format={format}
      height={260}
      legend
    />
  );
}
