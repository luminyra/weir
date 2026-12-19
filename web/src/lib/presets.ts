import type { PresetModel, Price } from "./api";

// rate reads one meter's rate of a price as a number, or undefined.
export function rate(p: Price | undefined, meter: string): number | undefined {
  const v = p?.rates?.[meter];
  if (v === undefined || v === "") return undefined;
  const n = Number(v);
  return Number.isFinite(n) ? n : undefined;
}

// perMillion writes a rate in dollars per million briefly: $3, $0.15, $0.0028.
export function perMillion(n: number | undefined, symbol = "$"): string {
  if (n === undefined) return "—";
  if (n === 0) return symbol + "0";
  const digits = n >= 10 ? 1 : n >= 0.1 ? 2 : 4;
  return symbol + Number(n.toFixed(digits)).toString();
}

// brief describes a model in a line: input and output per million and
// the context window.
export function brief(m: PresetModel): string {
  const p = m.charged ?? m.price;
  const parts: string[] = [];
  const input = rate(p, "input_tokens");
  const output = rate(p, "output_tokens");
  if (input !== undefined) parts.push(output ? `${perMillion(input)} / ${perMillion(output)}` : perMillion(input));
  if (m.info.context) parts.push(tokens(m.info.context));
  return parts.join(" · ");
}

// tokens writes a token count briefly: 128k, 1M, 1.05M.
export function tokens(n: number): string {
  if (n >= 1e6) return `${Number((n / 1e6).toFixed(2))}M`;
  if (n >= 1e3) return `${Math.round(n / 1e3)}k`;
  return String(n);
}

// Suggestion is a model name offered as you type, with a line about it.
export interface Suggestion {
  value: string;
  detail: string;
}

// testModel is the model a new provider of a preset is tested with: its
// cheapest chat model by input price, or none when the preset lists none.
export function testModel(known: PresetModel[], preset: string | undefined): string {
  const chat = known.filter((m) => m.preset === preset && (m.kind ?? "chat") === "chat");
  const price = (m: PresetModel) => rate(m.price, "input_tokens") ?? Number.POSITIVE_INFINITY;
  return [...chat].sort((a, b) => price(a) - price(b))[0]?.model ?? "";
}

// suggestions are the known models a route target of a provider may name:
// those of the provider's preset, of the route's kind, with their price
// and context; any preset's when the provider's has none.
export function suggestions(known: PresetModel[], preset: string | undefined, kind: string): Suggestion[] {
  const ofKind = known.filter((m) => (m.kind ?? "chat") === kind);
  const own = ofKind.filter((m) => m.preset === preset);
  const seen = new Set<string>();
  return (own.length ? own : ofKind).filter((m) => !seen.has(m.model) && seen.add(m.model)).map((m) => ({ value: m.model, detail: brief(m) }));
}

// detailOf is the line about a model by its name: from the provider's
// preset when it lists the model, else from any preset that does.
export function detailOf(known: PresetModel[], preset: string | undefined, model: string): string {
  const m = known.find((k) => k.model === model && k.preset === preset) ?? known.find((k) => k.model === model);
  return m ? brief(m) : "";
}

// providerSuggestions are the models a route target of a provider may
// name: those the provider lists, first, then the known ones of its
// preset (see suggestions).
export function providerSuggestions(listed: string[] | undefined, known: PresetModel[], preset: string | undefined, kind: string): Suggestion[] {
  const own = (listed ?? []).map((model) => ({ value: model, detail: detailOf(known, preset, model) }));
  const seen = new Set(own.map((s) => s.value));
  return [...own, ...suggestions(known, preset, kind).filter((s) => !seen.has(s.value))];
}

// unlisted reports whether a target names a model its provider's list
// leaves out; a provider without a list allows any.
export function unlisted(listed: string[] | undefined, model: string): boolean {
  const m = model.trim();
  return !!m && !!listed?.length && !listed.includes(m);
}

// picked is a provider's model list after picking from the upstream's:
// the models the upstream does not list stay, in their order, then the
// picked ones in the upstream's order.
export function picked(chosen: string[], upstream: string[], selected: Set<string>): string[] {
  const offered = new Set(upstream);
  return [...chosen.filter((m) => !offered.has(m)), ...upstream.filter((m) => selected.has(m))];
}

// matching are the names that contain query, ignoring case.
export function matching(names: string[], query: string): string[] {
  const q = query.trim().toLowerCase();
  return q ? names.filter((n) => n.toLowerCase().includes(q)) : names;
}
