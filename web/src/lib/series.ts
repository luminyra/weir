import type { UsageRow } from "./api";

// Splits turn a usage summary split by a second dimension, such as days by
// model, into one row per day with a column per value of the dimension.
// The busiest values by requests keep a column each, in that order, and
// the rest fold into "other"; ranking by requests rather than by the
// measure shown keeps each value's color when the measure changes. A
// column's key is its rank, s0 for the busiest, so it can name a CSS
// variable whatever the value is.

export interface Pivot {
  keys: { key: string; label: string }[];
  other: boolean;
  rows: (Record<string, number> & { x: string })[];
}

export function pivot(rows: UsageRow[], xs: string[], measure: (r: UsageRow) => number, top = 5, label = (r: UsageRow) => r.split_name || r.split || "—"): Pivot {
  const totals = new Map<string, { n: number; label: string }>();
  for (const r of rows) {
    const k = r.split ?? "";
    const t = totals.get(k) ?? { n: 0, label: label(r) };
    t.n += r.requests;
    totals.set(k, t);
  }
  const ranked = [...totals.entries()].sort((a, b) => b[1].n - a[1].n || a[0].localeCompare(b[0]));
  const kept = new Map(ranked.slice(0, top).map(([k], i) => [k, `s${i}`]));
  const other = ranked.length > top;
  const byX = new Map(xs.map((x) => [x, { x } as Record<string, number> & { x: string }]));
  for (const r of rows) {
    const row = byX.get(r.group);
    if (!row) continue;
    const k = kept.get(r.split ?? "") ?? "other";
    row[k] = (row[k] ?? 0) + measure(r);
  }
  const keys = ranked.slice(0, top).map(([, t], i) => ({ key: `s${i}`, label: t.label }));
  for (const row of byX.values()) {
    for (const { key } of keys) row[key] ??= 0;
    if (other) row.other ??= 0;
  }
  return { keys, other, rows: [...byX.values()] };
}

// byGroup gathers the rows of a split summary by its first dimension.
export function byGroup(rows: UsageRow[]): Map<string, UsageRow[]> {
  const out = new Map<string, UsageRow[]>();
  for (const r of rows) out.set(r.group, [...(out.get(r.group) ?? []), r]);
  return out;
}

// unusual is the cost above which a day costs unusually much: two standard
// deviations over the mean of the days that cost anything. Under seven of
// them there is no telling.
export function unusual(values: number[]): number {
  const priced = values.filter((v) => v > 0);
  if (priced.length < 7) return Infinity;
  const mean = priced.reduce((a, b) => a + b, 0) / priced.length;
  const sd = Math.sqrt(priced.reduce((a, b) => a + (b - mean) ** 2, 0) / priced.length);
  return mean + 2 * sd;
}
