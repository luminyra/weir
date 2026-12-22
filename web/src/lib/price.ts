import { type FormError, fromRows, isNumber, type KV, row, splitList, toRows } from "./kv.ts";

// The meters a price is charged by, the common ones first.
export const commonMeters = ["input_tokens", "output_tokens", "cache_read_tokens", "cache_write_5m_tokens", "cache_write_1h_tokens"] as const;
export const otherMeters = ["reasoning_tokens", "audio_input_tokens", "audio_output_tokens", "image_input_tokens", "image_output_tokens", "web_search_calls", "requests", "images", "output_images", "audio_seconds", "input_characters", "seconds"] as const;
export const allMeters = [...commonMeters, ...otherMeters];

// The service tiers vendors offer.
export const serviceTierNames = ["batch", "flex", "priority"] as const;

export interface TierDraft {
  above: string;
  // on are the meters summed against above; empty is the prompt's.
  on: string;
  rates: KV[];
}

export interface ServiceTierDraft {
  name: string;
  // factor scales every line; empty is 1.
  factor: string;
  rates: KV[];
  tiers: TierDraft[];
}

// A PriceDraft is a model's price as the form holds it: the common
// meters as fields, other meters as rows, long-context tiers and service
// tiers. extra keeps what the form does not show.
export interface PriceDraft {
  rates: Record<string, string>;
  more: KV[];
  tiers: TierDraft[];
  serviceTiers: ServiceTierDraft[];
  extra: Record<string, unknown>;
}

type Obj = Record<string, unknown>;
const obj = (v: unknown): Obj => (v && typeof v === "object" && !Array.isArray(v) ? (v as Obj) : {});
const str = (v: unknown) => (v === undefined || v === null ? "" : String(v));
const rateRows = (r: unknown) => toRows(obj(r));
const rateObj = (rows: KV[]) => Object.fromEntries(Object.entries(fromRows(rows)).filter(([, v]) => v !== "")) as Record<string, string>;

const tierDraft = (t: unknown): TierDraft => {
  const o = obj(t);
  return { above: str(o.above), on: (Array.isArray(o.on) ? o.on.map(String) : []).join(", "), rates: rateRows(o.rates) };
};

const tierOut = (t: TierDraft): Obj | null => {
  const rates = rateObj(t.rates);
  // A tier without a number to start above is left out; validatePrice
  // says why.
  if (!isNumber(t.above) || !Object.keys(rates).length) return null;
  const on = splitList(t.on);
  return { ...(on.length ? { on } : {}), above: Number(t.above), rates };
};

export const blankTier = (): TierDraft => ({ above: "200000", on: "", rates: [row("input_tokens"), row("output_tokens")] });
export const blankServiceTier = (name = "batch"): ServiceTierDraft => ({ name, factor: name === "batch" ? "0.5" : "", rates: [], tiers: [] });

export function toPriceDraft(price: unknown): PriceDraft {
  const p = obj(price);
  const rates = obj(p.rates);
  return {
    rates: Object.fromEntries(commonMeters.map((m) => [m, str(rates[m])])),
    more: toRows(Object.fromEntries(Object.entries(rates).filter(([k]) => !(commonMeters as readonly string[]).includes(k)))),
    tiers: (Array.isArray(p.tiers) ? p.tiers : []).map(tierDraft),
    serviceTiers: Object.entries(obj(p.service_tiers)).map(([name, v]) => {
      const s = obj(v);
      const f = str(s.factor);
      return { name, factor: f === "0" ? "" : f, rates: rateRows(s.rates), tiers: (Array.isArray(s.tiers) ? s.tiers : []).map(tierDraft) };
    }),
    extra: Object.fromEntries(Object.entries(p).filter(([k]) => !["rates", "tiers", "service_tiers"].includes(k))),
  };
}

// fromPriceDraft writes the form's price as the API takes it, or
// undefined when it prices nothing.
export function fromPriceDraft(d: PriceDraft): Obj | undefined {
  const rates = { ...Object.fromEntries(Object.entries(d.rates).filter(([, v]) => v.trim() !== "").map(([k, v]) => [k, v.trim()])), ...rateObj(d.more) };
  const tiers = d.tiers.map(tierOut).filter((t): t is Obj => !!t);
  const service: Obj = {};
  for (const s of d.serviceTiers) {
    const name = s.name.trim();
    if (!name) continue;
    const r = rateObj(s.rates);
    const st = s.tiers.map(tierOut).filter((t): t is Obj => !!t);
    const tier: Obj = { ...(Object.keys(r).length ? { rates: r } : {}), ...(st.length ? { tiers: st } : {}), ...(s.factor.trim() ? { factor: s.factor.trim() } : {}) };
    if (Object.keys(tier).length) service[name] = tier;
  }
  const out: Obj = { ...d.extra, ...(Object.keys(rates).length ? { rates } : {}), ...(tiers.length ? { tiers } : {}), ...(Object.keys(service).length ? { service_tiers: service } : {}) };
  return Object.keys(out).length ? out : undefined;
}

// PriceErrors are the problems of the form's price, each keyed by the
// field's path in the draft (tiers.0.above, serviceTiers.1.factor,
// serviceTiers.1.tiers.0.above) with the i18n key of what is wrong.
export type PriceErrors = Record<string, FormError>;

// validatePrice checks what fromPriceDraft would drop or send wrong: a
// tier with rates needs a number of tokens to start above, and a factor
// is an amount.
export function validatePrice(d: PriceDraft): PriceErrors {
  const errors: PriceErrors = {};
  const tiers = (ts: TierDraft[], at: string) =>
    ts.forEach((t, i) => {
      if (!Object.keys(rateObj(t.rates)).length && t.above.trim() === "") return;
      if (t.above.trim() === "") errors[`${at}.${i}.above`] = "forms.required";
      else if (!isNumber(t.above)) errors[`${at}.${i}.above`] = "forms.nonNegative";
    });
  tiers(d.tiers, "tiers");
  d.serviceTiers.forEach((s, i) => {
    if (s.factor.trim() && !isNumber(s.factor)) errors[`serviceTiers.${i}.factor`] = "forms.decimal";
    tiers(s.tiers, `serviceTiers.${i}.tiers`);
  });
  return errors;
}
