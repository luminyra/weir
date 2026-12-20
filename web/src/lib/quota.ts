import { type FormError, isNumber, rowId } from "./kv.ts";

// The quota readers weir has; "" keeps the preset's, "off" reads none.
export const quotaKinds = ["", "off", "deepseek", "moonshot", "openrouter", "siliconflow", "minimax", "grok", "zhipu", "kimi", "sub2api", "newapi", "json"] as const;
export type QuotaKind = (typeof quotaKinds)[number];

export interface WindowDraft {
  // id keeps the row while others are removed; never sent.
  id: string;
  name: string;
  // by is whether the path reads what is used or what remains.
  by: "used" | "remaining";
  path: string;
  limit: string;
  reset: string;
  extra: Record<string, unknown>;
}

// A QuotaDraft is a provider's quota source as the form holds it.
export interface QuotaDraft {
  kind: QuotaKind;
  url: string;
  auth: "" | "bearer" | "x-api-key" | "none";
  balance: string;
  currency: string;
  interval: string;
  lowBalance: string;
  windows: WindowDraft[];
  extra: Record<string, unknown>;
}

const obj = (v: unknown) => (v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : {});
const str = (v: unknown) => (v === undefined || v === null ? "" : String(v));
const without = (o: Record<string, unknown>, keys: string[]) => Object.fromEntries(Object.entries(o).filter(([k]) => !keys.includes(k)));

export const blankWindow = (): WindowDraft => ({ id: rowId(), name: "", by: "used", path: "", limit: "", reset: "", extra: {} });

// toQuotaDraft reads a provider's quota source; null is the preset's.
export function toQuotaDraft(q: unknown): QuotaDraft {
  const o = obj(q);
  const kind = (q ? str(o.kind) : "") as QuotaKind;
  return {
    kind: (quotaKinds as readonly string[]).includes(kind) ? kind : "json",
    url: str(o.url),
    auth: (str(o.auth) as QuotaDraft["auth"]) || "",
    balance: str(o.balance),
    currency: str(o.currency),
    interval: str(o.interval),
    lowBalance: str(o.low_balance),
    windows: (Array.isArray(o.windows) ? o.windows : []).map((w) => {
      const x = obj(w);
      const remaining = !x.used && !!x.remaining;
      return { id: rowId(), name: str(x.name), by: remaining ? "remaining" : "used", path: str(remaining ? x.remaining : x.used), limit: str(x.limit), reset: str(x.reset), extra: without(x, ["name", "used", "remaining", "limit", "reset"]) };
    }),
    extra: without(o, ["kind", "url", "auth", "balance", "currency", "interval", "low_balance", "windows"]),
  };
}

// fromQuotaDraft writes the form's source as the API takes it: null for
// the preset's, the kind alone for off.
export function fromQuotaDraft(d: QuotaDraft): Record<string, unknown> | null {
  if (d.kind === "") return null;
  if (d.kind === "off") return { kind: "off" };
  const q: Record<string, unknown> = { ...d.extra, kind: d.kind };
  if (d.url.trim()) q.url = d.url.trim();
  if (d.kind === "json") {
    if (d.auth) q.auth = d.auth;
    if (d.balance.trim()) q.balance = d.balance.trim();
    if (d.currency.trim()) q.currency = d.currency.trim();
    const windows = d.windows.filter((w) => w.name.trim() && w.limit.trim()).map((w) => ({ ...w.extra, name: w.name.trim(), [w.by]: w.path.trim(), limit: w.limit.trim(), ...(w.reset.trim() ? { reset: w.reset.trim() } : {}) }));
    if (windows.length) q.windows = windows;
  }
  if (d.interval.trim()) q.interval = d.interval.trim();
  if (isNumber(d.lowBalance)) q.low_balance = Number(d.lowBalance);
  return q;
}

// A duration as weir reads one: 30s, 10m, 1h30m.
const duration = /^(\d+(\.\d+)?(ns|us|µs|ms|s|m|h))+$/;

// QuotaErrors are the problems of the form's source, each an i18n key.
export type QuotaErrors = Partial<Record<"interval" | "lowBalance", FormError>>;

// validateQuota checks the fields fromQuotaDraft would send wrong or drop:
// the interval is a duration and the low balance an amount.
export function validateQuota(d: QuotaDraft): QuotaErrors {
  if (d.kind === "" || d.kind === "off") return {};
  const errors: QuotaErrors = {};
  if (d.interval.trim() && !duration.test(d.interval.trim())) errors.interval = "forms.duration";
  if (d.lowBalance.trim() && !isNumber(d.lowBalance)) errors.lowBalance = "forms.decimal";
  return errors;
}
