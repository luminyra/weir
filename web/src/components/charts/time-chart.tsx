import { EmptyState } from "@luminyra/console/empty-state";
import { ease } from "@luminyra/console/motion";
import { type ChartConfig, ChartContainer, ChartLegend, ChartLegendContent, ChartTooltip, ChartTooltipContent } from "@luminyra/console/ui/chart";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { ChartNoAxesColumn } from "lucide-react";
import { motion, useReducedMotion } from "motion/react";
import { type ReactNode, useId } from "react";
import { useTranslation } from "react-i18next";
import { Area, AreaChart, Bar, BarChart, CartesianGrid, Cell, Line, LineChart, XAxis, YAxis } from "recharts";

import { shortDay } from "@/lib/format";

// The console's charts: shadcn's chart container over Recharts, drawn with
// the theme's tokens and revealed left to right by Motion (Recharts' own
// animation stays off, so it never leaves a chart half drawn). Series take
// the palette's slots in a fixed order (see colors.ts).
// Marks are thin, the grid and axes recede, and every chart has a tooltip,
// a legend for two or more series and a table on its page.

export interface Series {
  // key names the series' value in each row, and its CSS variable:
  // letters, digits and dashes only.
  key: string;
  label: string;
  color: string;
  // dashed draws a line series dashed, for a measure that sits apart
  // from the others, such as a high percentile.
  dashed?: boolean;
}

export type Row = { x: string } & Record<string, number | string>;

// TimeChart plots series over days: areas or lines with a crosshair, or
// bars, stacked when there are several.
export function TimeChart({
  data,
  series,
  kind = "area",
  stacked = kind === "bar",
  format,
  height = 220,
  loading,
  empty,
  fill,
  syncId,
  axis = true,
  legend = series.length > 1,
  unit,
}: {
  data: Row[];
  series: Series[];
  kind?: "area" | "bar" | "line";
  stacked?: boolean;
  format: (v: number) => string;
  // unit, when "ms", writes the value axis in one unit: all seconds once
  // the top passes a second, rather than "1.1 s, 550 ms".
  unit?: "ms";
  height?: number;
  loading?: boolean;
  empty?: ReactNode;
  // fill colors a single bar series per day, such as today's bar.
  fill?: (row: Row, index: number) => string | undefined;
  // syncId lines up the crosshairs of charts that share the days.
  syncId?: string;
  // axis shows the day axis; a band under another chart hides it.
  axis?: boolean;
  legend?: boolean;
}) {
  const { t } = useTranslation();
  const still = useReducedMotion() ?? false;
  const id = useId().replace(/:/g, "");
  if (loading && data.length === 0) return <Skeleton className="w-full" style={{ height }} />;
  if (series.length === 0 || data.every((r) => series.every((s) => !Number(r[s.key])))) {
    return (
      <EmptyState icon={ChartNoAxesColumn} className="p-0" style={{ height }}>
        {empty ?? t("common.nothingInRange")}
      </EmptyState>
    );
  }
  // Legends and tooltips list the series in their order, not by name.
  const order = series.map((s) => s.key);
  const config: ChartConfig = Object.fromEntries(series.map((s) => [s.key, { label: s.label, color: s.color }]));
  // Room on the right for the last day's label, which centers on its bar.
  const margin = { top: 4, right: 20, bottom: 0, left: 0 };
  const top = Math.max(0, ...data.flatMap((d) => series.map((x) => Number(d[x.key] ?? 0))));
  const axisFormat = unit === "ms" && top >= 1000 ? (v: number) => `${Number((v / 1000).toFixed(1))} s` : format;
  const chrome = [
    <CartesianGrid key="grid" vertical={false} stroke="var(--chart-grid)" />,
    // Every chart over the same days marks the same days: every nth,
    // counted back from the last, so charts side by side agree.
    <XAxis key="x" dataKey="x" hide={!axis} ticks={dayTicks(data.map((d) => String(d.x)))} interval={0} tickFormatter={(v: string) => shortDay(v)} tickLine={false} axisLine={{ stroke: "var(--border)" }} tickMargin={8} />,
    // Round steps, in one unit along the axis (2 s, 1.5 s, 1 s, 0.5 s).
    <YAxis key="y" tickFormatter={(v: number) => (v === 0 ? "0" : axisFormat(v))} tickLine={false} axisLine={false} width={56} allowDecimals={false} tickCount={height < 120 ? 3 : 5} niceTicks="snap125" />,
    <ChartTooltip
      key="tip"
      cursor={kind === "bar" ? { fill: "var(--muted)", opacity: 0.6 } : { stroke: "var(--chart-other)", strokeWidth: 1 }}
      isAnimationActive={false}
      itemSorter={(item) => order.indexOf(String(item.dataKey))}
      content={<ChartTooltipContent indicator={kind === "line" ? "line" : "dot"} labelFormatter={(label) => shortDay(String(label), true)} valueFormatter={format} />}
    />,
    ...(legend
      ? [<ChartLegend key="legend" verticalAlign="top" itemSorter={(item) => order.indexOf(String(item.dataKey))} content={<ChartLegendContent verticalAlign="top" className="flex-wrap justify-start gap-x-4 gap-y-1.5" />} />]
      : []),
  ];
  return (
    <motion.div initial={still ? false : { opacity: 0, clipPath: "inset(0 100% 0 0)" }} animate={{ opacity: 1, clipPath: "inset(0 0% 0 0)" }} transition={{ duration: 0.6, ease }}>
      <ChartContainer config={config} className="aspect-auto w-full" style={{ height }}>
        {kind === "bar" ? (
          <BarChart data={data} margin={margin} barCategoryGap="18%" syncId={syncId} accessibilityLayer>
            {chrome}
            {series.map((s, i) => (
              <Bar
                key={s.key}
                dataKey={s.key}
                stackId={stacked ? "a" : undefined}
                fill={`var(--color-${s.key})`}
                stroke="var(--chart-surface, var(--card))"
                strokeWidth={stacked ? 1 : 0}
                radius={!stacked || i === series.length - 1 ? [4, 4, 0, 0] : 0}
                maxBarSize={28}
                isAnimationActive={false}
              >
                {fill && data.map((row, n) => <Cell key={row.x} fill={fill(row, n) ?? `var(--color-${s.key})`} />)}
              </Bar>
            ))}
          </BarChart>
        ) : kind === "line" ? (
          <LineChart data={data} margin={margin} syncId={syncId} accessibilityLayer>
            {chrome}
            {series.map((s) => (
              <Line key={s.key} dataKey={s.key} type="monotone" stroke={`var(--color-${s.key})`} strokeWidth={2} strokeDasharray={s.dashed ? "5 4" : undefined} dot={false} activeDot={{ r: 4, strokeWidth: 2, stroke: "var(--chart-surface, var(--card))" }} isAnimationActive={false} />
            ))}
          </LineChart>
        ) : (
          <AreaChart data={data} margin={margin} syncId={syncId} accessibilityLayer>
            <defs>
              {series.map((s) => (
                <linearGradient key={s.key} id={`${id}-${s.key}`} x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor={`var(--color-${s.key})`} stopOpacity={stacked ? 0.5 : 0.28} />
                  <stop offset="100%" stopColor={`var(--color-${s.key})`} stopOpacity={stacked ? 0.25 : 0.02} />
                </linearGradient>
              ))}
            </defs>
            {chrome}
            {series.map((s) => (
              <Area
                key={s.key}
                dataKey={s.key}
                type="monotone"
                stackId={stacked ? "a" : undefined}
                stroke={`var(--color-${s.key})`}
                strokeWidth={2}
                fill={`url(#${id}-${s.key})`}
                activeDot={{ r: 4, strokeWidth: 2, stroke: "var(--chart-surface, var(--card))" }}
                isAnimationActive={false}
              />
            ))}
          </AreaChart>
        )}
      </ChartContainer>
    </motion.div>
  );
}

// dayTicks picks about six days to label, every nth back from the last.
export function dayTicks(xs: string[]): string[] {
  if (xs.length <= 5) return xs;
  const step = Math.ceil(xs.length / 5);
  return xs.filter((_, i) => (xs.length - 1 - i) % step === 0);
}
