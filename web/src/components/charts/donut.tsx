import { EmptyState } from "@luminyra/console/empty-state";
import { type ChartConfig, ChartContainer } from "@luminyra/console/ui/chart";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { Cell, Pie, PieChart } from "recharts";

export interface Slice {
  key: string;
  label: string;
  // mark is a small icon beside the label in the legend, such as a
  // vendor's logo.
  mark?: ReactNode;
  value: number;
  color: string;
}

// Donut shows the parts of a total as a ring, with the total, or the part
// pointed at, in its middle and a legend with each part's share beside
// it. It keeps a fixed size: the ring 160px, the legend taking the rest.
export function Donut({ slices, format, total: totalLabel, empty }: { slices: Slice[]; format: (v: number) => string; total: string; empty?: string }) {
  const { t } = useTranslation();
  const [at, setAt] = useState<number | null>(null);
  const total = slices.reduce((s, x) => s + x.value, 0);
  if (total <= 0) return <EmptyState className="p-0" style={{ height: 180 }}>{empty ?? t("common.nothingInRange")}</EmptyState>;
  const config: ChartConfig = Object.fromEntries(slices.map((s) => [s.key, { label: s.label, color: s.color }]));
  const focus = at === null ? undefined : slices[at];
  return (
    <div className="flex flex-col items-center gap-5 sm:flex-row sm:items-center">
      <div className="relative size-40 shrink-0">
        <ChartContainer config={config} className="aspect-square size-40">
          <PieChart>
            <Pie data={slices} dataKey="value" nameKey="label" innerRadius={52} outerRadius={78} paddingAngle={slices.length > 1 ? 2 : 0} stroke="var(--chart-surface, var(--card))" strokeWidth={2} isAnimationActive={false} onMouseEnter={(_, i) => setAt(i)} onMouseLeave={() => setAt(null)}>
              {slices.map((s, i) => (
                <Cell key={s.key} fill={s.color} opacity={at === null || at === i ? 1 : 0.35} />
              ))}
            </Pie>
          </PieChart>
        </ChartContainer>
        <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center text-center">
          <span className="max-w-24 truncate text-[11px] text-muted-foreground">{focus ? focus.label : totalLabel}</span>
          <span className="text-base font-semibold tabular-nums">{format(focus ? focus.value : total)}</span>
        </div>
      </div>
      <ul className="flex w-full min-w-0 flex-col gap-2 text-sm">
        {slices.map((s, i) => (
          <li key={s.key} className="flex items-center gap-2" onPointerEnter={() => setAt(i)} onPointerLeave={() => setAt(null)}>
            <span className="size-2.5 shrink-0 rounded-[3px] bg-(--dot)" style={{ "--dot": s.color } as React.CSSProperties} aria-hidden="true" />
            {s.mark}
            <span className="min-w-0 flex-1 truncate">{s.label}</span>
            <span className="shrink-0 tabular-nums">{format(s.value)}</span>
            <span className="w-10 shrink-0 text-right text-xs text-muted-foreground tabular-nums">{Math.round((s.value / total) * 100)}%</span>
          </li>
        ))}
      </ul>
    </div>
  );
}
