// The service writes its problems in English, as "kind name: what is wrong".
// What the console knows it says in the reader's language; the words of the
// service stay with it, for who looks into it.

export type Known = "policy" | "proxy" | "provider" | "nesting" | "target" | "route";

export interface Problem {
  known?: Known;
  // name is the route, provider or policy it is about, and target the
  // provider and model a route asks in vain.
  name?: string;
  target?: string;
  raw: string;
}

export function readProblem(raw: string): Problem {
  const m = /^(content policy|provider|route) (.+?): ([^]*)$/.exec(raw);
  if (!m) return { raw };
  const [, kind, name, why] = m;
  if (kind === "content policy") return { known: "policy", name, raw };
  if (kind === "provider") return { known: why.startsWith("proxy: ") ? "proxy" : "provider", name, raw };
  const target = /^target (.+) names no usable provider$/.exec(why)?.[1];
  if (target) return { known: "target", name, target, raw };
  return { known: why.endsWith("its route targets are left out") ? "nesting" : "route", name, raw };
}

export type Refusal = "key" | "access" | "money" | "unreachable" | "failing";

// readRefusal is why weir turned something off by itself, by what the vendor
// answered.
export function readRefusal(raw = ""): Refusal {
  if (/\b401\b|unauthori[sz]ed|invalid.*key|authenticat/i.test(raw)) return "key";
  if (/\b402\b|billing|balance|credit|insufficient/i.test(raw)) return "money";
  if (/\b403\b|forbidden|permission/i.test(raw)) return "access";
  if (/dial|connect|timeout|timed out|no such host|refused|EOF/i.test(raw)) return "unreachable";
  return "failing";
}
