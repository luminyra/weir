// A KV is one row of a key-value editor: a header, an option, a member
// a rewrite rule sets. Forms hold every value as text.
export interface KV {
  key: string;
  value: string;
  // id keeps a row's identity while rows are added and removed, so an
  // editor's inputs keep their focus; it is never sent to the API.
  id?: string;
}

let lastId = 0;

// rowId is a new id for a row of a form, unique within the page.
export const rowId = () => `row-${++lastId}`;

// row is a new KV row with an id.
export const row = (key = "", value = ""): KV => ({ key, value, id: rowId() });

// FormError is the i18n key of what is wrong with a field of a form
// held outside react-hook-form.
export type FormError = "forms.required" | "forms.nonNegative" | "forms.decimal" | "forms.duration";

// isNumber is whether text is a plain non-negative decimal number, such
// as 32000 or 0.5.
export const isNumber = (text: string) => /^\d+(\.\d+)?$/.test(text.trim());

// parseValue reads a typed value as JSON when it is a JSON number,
// boolean, null, array or object, and as a string otherwise, so that
// 0.7, true and {"type":"enabled"} mean what they look like.
export function parseValue(text: string): unknown {
  const s = text.trim();
  if (s === "") return "";
  try {
    return JSON.parse(s) as unknown;
  } catch {
    return text;
  }
}

// showValue writes a value as parseValue reads it back: a string as it
// is, unless it would read as something else ("7", "true"), which keeps
// its quotes.
export function showValue(v: unknown): string {
  if (typeof v === "string") return typeof parseValue(v) === "string" ? v : JSON.stringify(v);
  return JSON.stringify(v);
}

// toRows lists an object's members as rows; typed values them as text.
export function toRows(obj: Record<string, unknown> | null | undefined, typed = false): KV[] {
  return Object.entries(obj ?? {}).map(([key, v]) => row(key, typed ? showValue(v) : String(v ?? "")));
}

// fromRows is the object of the rows with a key, later rows winning;
// typed parses each value as parseValue does.
export function fromRows(rows: KV[], typed = false): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const r of rows) {
    const k = r.key.trim();
    if (k) out[k] = typed ? parseValue(r.value) : r.value.trim();
  }
  return out;
}

// splitList reads a comma- or space-separated list.
export function splitList(text: string): string[] {
  return text
    .split(/[,\s]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}
