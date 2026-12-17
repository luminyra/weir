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

// suggestions are the known models a route target of a provider may name:
// those of the provider's preset, of the route's kind, with their price
// and context; any preset's when the provider's has none.
export function suggestions(known: PresetModel[], preset: string | undefined, kind: string): Suggestion[] {
  const ofKind = known.filter((m) => (m.kind ?? "chat") === kind);
  const own = ofKind.filter((m) => m.preset === preset);
  const seen = new Set<string>();
  return (own.length ? own : ofKind).filter((m) => !seen.has(m.model) && seen.add(m.model)).map((m) => ({ value: m.model, detail: brief(m) }));
}
