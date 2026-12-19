import { type FormError, fromRows, isNumber, type KV, row, rowId, splitList, toRows } from "./kv.ts";

// The APIs weir speaks: what an endpoint serves and what a rewrite rule
// may be limited to.
export const dialects = ["openai", "responses", "anthropic", "gemini", "rerank", "decisions"] as const;

// The changes a rule can make, in the order weir applies them.
export const actions = ["remove", "default", "set", "cap", "headers", "autoCache"] as const;
export type Action = (typeof actions)[number];

// A RuleDraft is a rewrite rule as the form holds it. extra keeps any
// member the form does not show, so that saving keeps it.
export interface RuleDraft {
  // id keeps the rule's card while others are removed; never sent.
  id: string;
  models: string;
  dialects: string[];
  remove: string;
  default: KV[];
  set: KV[];
  cap: KV[];
  headers: KV[];
  autoCache: "" | "on" | "off";
  // shown are the actions open in the form, even while empty.
  shown: Action[];
  extra: Record<string, unknown>;
}

type Rule = Record<string, unknown>;

const known = new Set(["models", "dialects", "remove", "default", "set", "cap", "headers", "auto_cache"]);

export const blankRule = (): RuleDraft => ({ id: rowId(), models: "", dialects: [], remove: "", default: [], set: [], cap: [], headers: [], autoCache: "", shown: [], extra: {} });

const obj = (v: unknown) => (v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : {});
const arr = (v: unknown) => (Array.isArray(v) ? v.map(String) : []);

// toDraft reads a rule of the API into the form.
export function toDraft(rule: unknown): RuleDraft {
  const r = obj(rule);
  const d: RuleDraft = {
    id: rowId(),
    models: arr(r.models).join(", "),
    dialects: arr(r.dialects),
    remove: arr(r.remove).join(", "),
    default: toRows(obj(r.default), true),
    set: toRows(obj(r.set), true),
    cap: toRows(obj(r.cap)),
    headers: toRows(obj(r.headers)),
    autoCache: r.auto_cache === true ? "on" : r.auto_cache === false ? "off" : "",
    shown: [],
    extra: Object.fromEntries(Object.entries(r).filter(([k]) => !known.has(k))),
  };
  d.shown = actions.filter((a) => (a === "remove" ? d.remove !== "" : a === "autoCache" ? d.autoCache !== "" : d[a].length > 0));
  return d;
}

// fromDraft writes the form's rule as the API takes it, leaving out what
// is empty.
export function fromDraft(d: RuleDraft): Rule {
  const r: Rule = { ...d.extra };
  const models = splitList(d.models);
  if (models.length) r.models = models;
  if (d.dialects.length) r.dialects = d.dialects;
  const remove = splitList(d.remove);
  if (remove.length) r.remove = remove;
  const def = fromRows(d.default, true);
  if (Object.keys(def).length) r.default = def;
  const set = fromRows(d.set, true);
  if (Object.keys(set).length) r.set = set;
  // A cap without a number is left out; validateRules says why.
  const cap = Object.fromEntries(
    Object.entries(fromRows(d.cap))
      .filter(([, v]) => isNumber(String(v)))
      .map(([k, v]) => [k, Number(v)]),
  );
  if (Object.keys(cap).length) r.cap = cap;
  const headers = fromRows(d.headers) as Record<string, string>;
  if (Object.keys(headers).length) r.headers = headers;
  if (d.autoCache) r.auto_cache = d.autoCache === "on";
  return r;
}

// isEmpty is a rule that changes nothing, which the API refuses; the
// form drops it rather than send it.
export const isEmpty = (r: Rule) => !["remove", "default", "set", "cap", "headers", "auto_cache"].some((k) => k in r);

// rules turns the form's rules into the API's, dropping the empty ones.
export const rules = (drafts: RuleDraft[]) => drafts.map(fromDraft).filter((r) => !isEmpty(r));

// RuleErrors are the problems of the form's rules: the id of each row
// that is wrong, with the i18n key of what is wrong with it.
export type RuleErrors = Record<string, FormError>;

// validateRules checks what the API would refuse or fromDraft would drop:
// a cap needs a limit of 0 or more. Rows without a name are ignored, as
// fromDraft ignores them.
export function validateRules(drafts: RuleDraft[]): RuleErrors {
  const errors: RuleErrors = {};
  drafts.forEach((d, i) =>
    d.cap.forEach((r, j) => {
      if (!r.key.trim()) return;
      const id = r.id ?? `${i}.cap.${j}`;
      if (!r.value.trim()) errors[id] = "forms.required";
      else if (!isNumber(r.value)) errors[id] = "forms.nonNegative";
    }),
  );
  return errors;
}

// Templates start a rule for what rules are most often for.
export const templates: Record<"thinking" | "capTokens" | "stripUnsupported" | "header", () => RuleDraft> = {
  thinking: () => ({ ...blankRule(), dialects: ["anthropic"], set: [row("thinking", '{"type":"enabled","budget_tokens":8000}')], shown: ["set"] }),
  capTokens: () => ({ ...blankRule(), cap: [row("max_tokens", "32000")], shown: ["cap"] }),
  stripUnsupported: () => ({ ...blankRule(), dialects: ["openai"], remove: "parallel_tool_calls, service_tier", shown: ["remove"] }),
  header: () => ({ ...blankRule(), headers: [row("X-Team")], shown: ["headers"] }),
};
