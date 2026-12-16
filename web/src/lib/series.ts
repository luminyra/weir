import type { UsageRow } from "./api";

// Splits turn a usage summary split by a second dimension, such as days by
// model, into one row per day with a column per value of the dimension.
// The busiest values by requests keep a column each, in that order, and
// the rest fold into "other"; ranking by requests rather than by the
// measure shown keeps each value's color when the measure changes.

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
  const kept = new Set(ranked.slice(0, top).map(([k]) => k));
  const other = ranked.length > top;
  const byX = new Map(xs.map((x) => [x, { x } as Record<string, number> & { x: string }]));
  for (const r of rows) {
    const row = byX.get(r.group);
    if (!row) continue;
    const k = kept.has(r.split ?? "") ? "s:" + (r.split ?? "") : "other";
    row[k] = (row[k] ?? 0) + measure(r);
  }
  const keys = ranked.slice(0, top).map(([k, t]) => ({ key: "s:" + k, label: t.label }));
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
