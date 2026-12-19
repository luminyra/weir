import i18next from "i18next";
import { z } from "zod";

// A credential's price rate and spend cap, checked and written apart from
// React so node:test can cover them.

// isRate reports whether text is a price rate weir takes: a decimal above
// 0, at most 1000, with at most three decimals.
export function isRate(text: string): boolean {
  const v = text.trim();
  if (!/^(\d+(\.\d{0,3})?|\.\d{1,3})$/.test(v)) return false;
  const n = Number(v);
  return n > 0 && n <= 1000;
}

// rateLabel writes a price rate as a multiplier: 1× when none is set.
export function rateLabel(rate: string | undefined): string {
  const n = rate === undefined || rate === "" ? 1 : Number(rate);
  return Number.isFinite(n) ? `${n}×` : `${rate}×`;
}

// isAmount reports whether text is a dollar amount above zero.
export function isAmount(text: string): boolean {
  const v = text.trim();
  return /^(\d+(\.\d*)?|\.\d+)$/.test(v) && Number(v) > 0;
}

// isDuration reports whether text is a positive duration as weir reads
// one: 5h, 30m, 1h30m, 90s.
export function isDuration(text: string): boolean {
  const v = text.trim();
  if (!/^(\d+(\.\d+)?(h|m|s|ms))+$/.test(v)) return false;
  return [...v.matchAll(/(\d+(?:\.\d+)?)/g)].some((m) => Number(m[1]) > 0);
}

// capShare is how much of a cap is spent, 0 to 1 and beyond.
export function capShare(spent: string | undefined, amount: string): number {
  const max = Number(amount);
  if (!(max > 0)) return 0;
  return Number(spent ?? 0) / max;
}

// The form fields of a rate and a cap, their messages in the console's
// language.

// rate is a price rate, or empty for the default of 1.
export const rate = z
  .string()
  .trim()
  .refine((v) => v === "" || isRate(v), { error: () => i18next.t("forms.rate") });

// amount is a cap's dollar amount, or empty for no cap.
export const amount = z
  .string()
  .trim()
  .refine((v) => v === "" || isAmount(v), { error: () => i18next.t("forms.amount") });

// duration is a custom window's length, or empty when a named window is
// picked.
export const duration = z
  .string()
  .trim()
  .refine((v) => v === "" || isDuration(v), { error: () => i18next.t("forms.duration") });
