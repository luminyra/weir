import { utcDay } from "./format.ts";

// The ranges the top bar offers on the pages that chart usage, in days
// ending today (UTC). A page's range lives in its URL as from and to.
export const presets = [7, 30, 90] as const;

export type Preset = (typeof presets)[number];

// fallback is the range a page shows when its URL names none.
export const fallback: Preset = 30;

export interface Range {
  from?: string;
  to?: string;
}

// fromOf is the first day of a preset ending today.
export function fromOf(days: number, now = new Date()): string {
  return utcDay(days - 1, now);
}

// presetOf names the preset a range is, if it is one: it ends today (or
// names no end) and starts that many days before.
export function presetOf(r: Range, now = new Date()): Preset | undefined {
  if (r.to && r.to !== utcDay(0, now)) return undefined;
  const from = r.from ?? fromOf(fallback, now);
  return presets.find((n) => fromOf(n, now) === from);
}
