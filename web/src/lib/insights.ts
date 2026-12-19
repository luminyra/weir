// Pure summaries of the usage log for the console's insight charts.

// A Rec is what the summaries read of a usage record.
export interface Rec {
  created_at: string;
  status: number;
  error_kind?: string;
}

// heat counts requests by weekday (0 Monday … 6 Sunday) and hour, in the
// browser's time zone: grid[day][hour].
export function heat(recs: Rec[]): number[][] {
  const grid = Array.from({ length: 7 }, () => Array.from({ length: 24 }, () => 0));
  for (const r of recs) {
    const d = new Date(r.created_at);
    if (Number.isNaN(d.getTime())) continue;
    grid[(d.getDay() + 6) % 7][d.getHours()]++;
  }
  return grid;
}

// Bins of request durations, in milliseconds: each the upper bound of
// a bin, the last open.
export const durationBins = [500, 1000, 2000, 4000, 8000, 15000, 30000, 60000, Infinity];

// histogram counts values into bins whose upper bounds are bounds; a
// value equal to a bound falls in the bin below it.
export function histogram(values: number[], bounds: number[] = durationBins): number[] {
  const out = Array.from({ length: bounds.length }, () => 0);
  for (const v of values) {
    if (!(v > 0)) continue;
    const i = bounds.findIndex((b) => v <= b);
    out[i < 0 ? bounds.length - 1 : i]++;
  }
  return out;
}

// binLabel names a bin by its upper bound: "≤0.5s", "≤2s", ">60s".
export function binLabel(bounds: number[], i: number): string {
  const s = (ms: number) => `${Number((ms / 1000).toFixed(1))}s`;
  return bounds[i] === Infinity ? `>${s(bounds[i - 1] ?? 0)}` : `≤${s(bounds[i])}`;
}

// failures counts the failed requests by error kind, busiest first; a
// failure with no kind counts as its HTTP status.
export function failures(recs: Rec[]): { kind: string; count: number }[] {
  const m = new Map<string, number>();
  for (const r of recs) {
    if (r.status < 400 && !r.error_kind) continue;
    const k = r.error_kind || String(r.status);
    m.set(k, (m.get(k) ?? 0) + 1);
  }
  return [...m].map(([kind, count]) => ({ kind, count })).sort((a, b) => b.count - a.count || a.kind.localeCompare(b.kind));
}

// cacheShare is the share of input read from the prompt cache, 0..1, or
// undefined when there was no input.
export function cacheShare(input: number, cacheRead: number): number | undefined {
  const all = input + cacheRead;
  return all > 0 ? cacheRead / all : undefined;
}

// top keeps the n largest items and sums the rest into one "other" item,
// so that a chart's slots never cycle.
export function top<T extends { value: number }>(items: T[], n: number, other: (value: number) => T): T[] {
  const sorted = [...items].sort((a, b) => b.value - a.value);
  if (sorted.length <= n) return sorted;
  const rest = sorted.slice(n - 1).reduce((s, i) => s + i.value, 0);
  return [...sorted.slice(0, n - 1), other(rest)];
}
