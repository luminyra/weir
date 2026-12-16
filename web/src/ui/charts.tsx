import { motion, useReducedMotion } from "motion/react";
import { type ReactNode, useId, useMemo, useSyncExternalStore } from "react";
import { Area, AreaChart, Bar, BarChart, CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";

import { useT } from "../lib/lang";
import { Empty, Skeleton } from "./display";

// The console's charts: Recharts drawn with the theme's tokens, revealed
// left to right by Motion (Recharts' own animation stays off, so it never
// leaves a chart half drawn). Series
// take the palette's slots in a fixed order (see styles.css), so a series
// keeps its color whatever else is shown; past six, the rest fold into
// "Other". Marks are thin, the grid and axes recede, and every chart has
// a tooltip, a legend for two or more series and a table on its page.

export const OTHER = "__other";

export function color(slot: number): string {
  return slot < 0 ? "var(--chart-other)" : `var(--chart-${(slot % 6) + 1})`;
}

export interface Series {
  key: string;
  label: string;
  color: string;
}

export type Row = { x: string } & Record<string, number | string>;

type Format = (v: number) => string;

// SVG presentation attributes take no var(), so the chart's colors are
// resolved to plain values here, again whenever the scheme changes.
function subscribe(change: () => void) {
  const media = matchMedia("(prefers-color-scheme: dark)");
  const classes = new MutationObserver(change);
  media.addEventListener("change", change);
  classes.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "data-theme"] });
  return () => {
    media.removeEventListener("change", change);
    classes.disconnect();
  };
}

function scheme(): string {
  return document.documentElement.className + (matchMedia("(prefers-color-scheme: dark)").matches ? " dark" : " light");
}

export function useColors(colors: string[]): string[] {
  const key = useSyncExternalStore(subscribe, scheme);
  const list = colors.join("|");
  return useMemo(() => {
    const probe = document.createElement("span");
    probe.hidden = true;
    document.body.append(probe);
    const out = list.split("|").map((c) => {
      probe.style.color = "";
      probe.style.color = c;
      return getComputedStyle(probe).color;
    });
    probe.remove();
    return out;
    // key re-resolves the colors when the scheme changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [list, key]);
}

const chrome = ["var(--lm-surface)", "var(--chart-grid)", "var(--lm-muted)", "var(--lm-line)", "var(--lm-neutral-600)", "var(--lm-neutral-200)"];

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
  tick = shortDay,
}: {
  data: Row[];
  series: Series[];
  kind?: "area" | "bar" | "line";
  stacked?: boolean;
  format: Format;
  height?: number;
  loading?: boolean;
  empty?: ReactNode;
  tick?: (x: string, full?: boolean) => string;
}) {
  const t = useT();
  const still = useReducedMotion() ?? false;
  const resolved = useColors([...chrome, ...series.map((s) => s.color)]);
  const [surface, grid, muted, line, cursor, band] = resolved;
  const paint = resolved.slice(chrome.length);
  const axis = { fontSize: 12, fill: muted };
  const tickValue = (v: number) => (v === 0 ? "0" : format(v));
  const id = useId().replace(/:/g, "");
  if (loading && data.length === 0) return <div style={{ height }}><Skeleton className="size-full" /></div>;
  const blank = series.length === 0 || data.every((r) => series.every((s) => !Number(r[s.key])));
  if (blank) {
    return (
      <div className="flex items-center justify-center" style={{ height }}>
        <Empty>{empty ?? t("Nothing in this range.", "这段时间没有数据。")}</Empty>
      </div>
    );
  }
  const common = {
    data,
    margin: { top: 8, right: 4, bottom: 0, left: 0 },
    accessibilityLayer: true,
  };
  const children = [
    <CartesianGrid key="grid" vertical={false} stroke={grid} />,
    <XAxis key="x" dataKey="x" tickFormatter={(v: string) => tick(v)} tick={axis} tickLine={false} axisLine={{ stroke: line }} minTickGap={24} tickMargin={8} />,
    <YAxis key="y" tickFormatter={tickValue} tick={axis} tickLine={false} axisLine={false} width={56} allowDecimals={false} />,
    <Tooltip
      key="tip"
      cursor={kind === "bar" ? { fill: band, opacity: 0.6 } : { stroke: cursor, strokeWidth: 1 }}
      content={({ active, payload, label }) => (active && payload?.length ? <TipBox title={tick(String(label), true)} rows={series.map((s) => ({ ...s, value: Number(payload[0]?.payload?.[s.key] ?? 0) }))} format={format} /> : null)}
      isAnimationActive={false}
    />,
  ];
  return (
    <div>
      {series.length > 1 && <Legend series={series} kind={kind} />}
      <motion.div
        initial={still ? false : { opacity: 0, clipPath: "inset(0 100% 0 0)" }}
        animate={{ opacity: 1, clipPath: "inset(0 0% 0 0)" }}
        transition={{ duration: 0.6, ease: [0.22, 1, 0.36, 1] }}
      >
      <ResponsiveContainer width="100%" height={height}>
        {kind === "bar" ? (
          <BarChart {...common} barCategoryGap="18%">
            {children}
            {series.map((s, i) => (
              <Bar
                key={s.key}
                dataKey={s.key}
                name={s.label}
                stackId={stacked ? "a" : undefined}
                fill={paint[i]}
                stroke={surface}
                strokeWidth={stacked ? 1 : 0}
                radius={!stacked || i === series.length - 1 ? [4, 4, 0, 0] : 0}
                maxBarSize={28}
                isAnimationActive={false}
              />
            ))}
          </BarChart>
        ) : kind === "line" ? (
          <LineChart {...common}>
            {children}
            {series.map((s, i) => (
              <Line key={s.key} dataKey={s.key} name={s.label} type="monotone" stroke={paint[i]} strokeWidth={2} dot={false} activeDot={{ r: 4, strokeWidth: 2, stroke: surface }} isAnimationActive={false} />
            ))}
          </LineChart>
        ) : (
          <AreaChart {...common}>
            <defs>
              {series.map((s, i) => (
                <linearGradient key={s.key} id={`${id}-${i}`} x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor={paint[i]} stopOpacity={stacked ? 0.5 : 0.28} />
                  <stop offset="100%" stopColor={paint[i]} stopOpacity={stacked ? 0.25 : 0.02} />
                </linearGradient>
              ))}
            </defs>
            {children}
            {series.map((s, i) => (
              <Area
                key={s.key}
                dataKey={s.key}
                name={s.label}
                type="monotone"
                stackId={stacked ? "a" : undefined}
                stroke={paint[i]}
                strokeWidth={2}
                fill={`url(#${id}-${i})`}
                activeDot={{ r: 4, strokeWidth: 2, stroke: surface }}
                isAnimationActive={false}
              />
            ))}
          </AreaChart>
        )}
      </ResponsiveContainer>
      </motion.div>
    </div>
  );
}

// TipBox is a chart's tooltip: the values lead, each keyed by a short
// stroke of its series' color.
function TipBox({ title, rows, format }: { title: string; rows: (Series & { value: number })[]; format: Format }) {
  const shown = rows.length > 8 ? rows.filter((r) => r.value !== 0) : rows;
  return (
    <div className="material-menu min-w-40 bg-surface px-3 py-2 text-label-12">
      <p className="mb-1.5 text-muted">{title}</p>
      <ul className="flex flex-col gap-1">
        {shown.map((r) => (
          <li key={r.key} className="flex items-center gap-2">
            <span className="h-0.5 w-3 rounded-full" style={{ background: r.color }} aria-hidden="true" />
            <span className="text-muted">{r.label}</span>
            <span className="ml-auto pl-4 font-medium text-ink tabular-nums">{format(r.value)}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

export function Legend({ series, kind = "bar" }: { series: Series[]; kind?: "area" | "bar" | "line" }) {
  return (
    <ul className="mb-3 flex flex-wrap gap-x-4 gap-y-1.5 text-label-12 text-muted">
      {series.map((s) => (
        <li key={s.key} className="flex items-center gap-1.5">
          <span className={kind === "line" ? "h-0.5 w-3 rounded-full" : "size-2.5 rounded-[3px]"} style={{ background: s.color }} aria-hidden="true" />
          {s.label}
        </li>
      ))}
    </ul>
  );
}

export interface Share {
  key: string;
  label: ReactNode;
  value: number;
  color: string;
  note?: ReactNode;
}

// BarList ranks parts of a whole as horizontal bars, each with its value
// and share.
export function BarList({ items, format, empty }: { items: Share[]; format: Format; empty?: ReactNode }) {
  const t = useT();
  const total = items.reduce((n, i) => n + i.value, 0);
  const max = Math.max(0, ...items.map((i) => i.value));
  if (max === 0) return <Empty>{empty ?? t("Nothing yet.", "暂无数据。")}</Empty>;
  return (
    <ul className="flex flex-col gap-3 p-4">
      {items.map((i, n) => (
        <li key={i.key} className="flex flex-col gap-1.5">
          <div className="flex items-baseline justify-between gap-3 text-copy-14">
            <span className="flex min-w-0 items-center gap-2">
              <span className="size-2.5 shrink-0 rounded-[3px]" style={{ background: i.color }} aria-hidden="true" />
              <span className="truncate">{i.label}</span>
              {i.note && <span className="text-label-12 text-muted">{i.note}</span>}
            </span>
            <span className="shrink-0 tabular-nums">
              {format(i.value)}
              <span className="ml-2 inline-block w-11 text-right text-label-12 text-muted">{total ? `${Math.round((i.value / total) * 100)}%` : ""}</span>
            </span>
          </div>
          <div className="h-1.5 overflow-hidden rounded-full bg-neutral-200">
            <motion.div
              className="h-full rounded-full"
              style={{ background: i.color }}
              initial={{ width: 0 }}
              animate={{ width: `${(i.value / max) * 100}%` }}
              transition={{ duration: 0.5, ease: [0.22, 1, 0.36, 1], delay: n * 0.03 }}
            />
          </div>
        </li>
      ))}
    </ul>
  );
}

// Sparkline draws a small trend without axes, for a table cell.
export function Sparkline({ values, stroke = "var(--chart-1)", width = 96, height = 24 }: { values: number[]; stroke?: string; width?: number; height?: number }) {
  const [paint] = useColors([stroke]);
  if (values.length < 2 || values.every((v) => v === 0)) return <span className="text-muted">—</span>;
  const data = values.map((v, i) => ({ x: String(i), v }));
  return (
    <span className="inline-block align-middle" style={{ width, height }} aria-hidden="true">
      <LineChart width={width} height={height} data={data} margin={{ top: 2, right: 2, bottom: 2, left: 2 }}>
        <YAxis hide domain={[0, "dataMax"]} />
        <Line dataKey="v" type="monotone" stroke={paint} strokeWidth={1.5} dot={false} isAnimationActive={false} />
      </LineChart>
    </span>
  );
}

// days lists the UTC days from from to to, inclusive, as YYYY-MM-DD, the
// days weir groups usage by; quiet days stay as zeros rather than vanish.
export function days(from: string, to: string): string[] {
  const out: string[] = [];
  const d = new Date(from + "T00:00:00Z");
  const end = new Date(to + "T00:00:00Z");
  for (let i = 0; d <= end && i < 400; i++) {
    out.push(d.toISOString().slice(0, 10));
    d.setUTCDate(d.getUTCDate() + 1);
  }
  return out;
}

// shortDay writes a UTC day as "Dec 3", or in full for a tooltip.
export function shortDay(day: string, full = false): string {
  const d = new Date(day + "T00:00:00Z");
  if (Number.isNaN(d.getTime())) return day;
  return d.toLocaleDateString(undefined, full ? { weekday: "short", month: "short", day: "numeric", timeZone: "UTC" } : { month: "short", day: "numeric", timeZone: "UTC" });
}
