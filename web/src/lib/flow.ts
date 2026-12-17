import type { UsageRow } from "./api";

// The overview's flow: requests from applications through routes to the
// providers that served them, laid out as three columns of nodes joined
// by bands as wide as their traffic. It is built from two split usage
// summaries, by=application&split=route and by=route&split=provider.

export type Column = 0 | 1 | 2;

export type NodeState = "ok" | "partial" | "off" | "unserved";

export interface FlowNode {
  id: string;
  column: Column;
  key: string;
  label: string;
  requests: number;
  errors: number;
  state: NodeState;
  // Set by layout.
  y: number;
  height: number;
}

export interface FlowLink {
  id: string;
  source: FlowNode;
  target: FlowNode;
  requests: number;
  errors: number;
  // Set by layout: where the band leaves its source and enters its
  // target, at the band's middle, and its width.
  sy: number;
  ty: number;
  width: number;
}

export interface Flow {
  nodes: FlowNode[];
  links: FlowLink[];
  total: number;
}

export interface FlowNames {
  application: (id: string) => string;
  route: (name: string) => string;
  provider: (name: string) => string;
  other: string;
}

// A band fails when at least this share of its requests failed.
export const failing = 0.05;

export const other = "\u0000other";

interface Edge {
  from: string;
  to: string;
  requests: number;
  errors: number;
}

// keep returns the busiest keys of a column by requests, up to max, and
// folds the rest into other when more than one would be left over. Pinned
// keys, such as a provider that is off, are always kept.
function keep(totals: Map<string, number>, max: number, pinned: (key: string) => boolean = () => false): Set<string> {
  const ranked = [...totals.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).map(([k]) => k);
  if (ranked.length <= max + 1) return new Set(ranked);
  const pins = ranked.filter(pinned);
  return new Set([...pins, ...ranked.filter((k) => !pins.includes(k)).slice(0, Math.max(0, max - pins.length))]);
}

function fold(edges: Edge[], fromKept: Set<string>, toKept: Set<string>): Edge[] {
  const out = new Map<string, Edge>();
  for (const e of edges) {
    const from = fromKept.has(e.from) ? e.from : other;
    const to = toKept.has(e.to) ? e.to : other;
    const k = `${from}\u0001${to}`;
    const prev = out.get(k);
    if (prev) {
      prev.requests += e.requests;
      prev.errors += e.errors;
    } else out.set(k, { from, to, requests: e.requests, errors: e.errors });
  }
  return [...out.values()];
}

// buildFlow joins the two summaries into nodes and links. A provider of
// "" stands for requests no provider served; states marks providers that
// are off or have credentials off.
export function buildFlow(appRoute: UsageRow[], routeProvider: UsageRow[], names: FlowNames, states: (provider: string) => NodeState = () => "ok", max: [number, number, number] = [5, 7, 6]): Flow {
  const ar: Edge[] = appRoute.filter((r) => r.requests > 0).map((r) => ({ from: r.group, to: r.split ?? "", requests: r.requests, errors: r.errors }));
  const rp: Edge[] = routeProvider.filter((r) => r.requests > 0).map((r) => ({ from: r.group, to: r.split ?? "", requests: r.requests, errors: r.errors }));
  const sum = (edges: Edge[], side: "from" | "to") => edges.reduce((m, e) => m.set(e[side], (m.get(e[side]) ?? 0) + e.requests), new Map<string, number>());
  const apps = keep(sum(ar, "from"), max[0]);
  const routeTotals = sum(ar, "to");
  for (const [k, v] of sum(rp, "from")) routeTotals.set(k, Math.max(v, routeTotals.get(k) ?? 0));
  const routes = keep(routeTotals, max[1]);
  // Requests no provider served, and providers that are not wholly on,
  // keep a node of their own whatever their traffic.
  const providers = keep(sum(rp, "to"), max[2], (k) => k === "" || states(k) !== "ok");
  const left = fold(ar, apps, routes);
  const right = fold(rp, routes, providers);

  const nodes = new Map<string, FlowNode>();
  const node = (column: Column, key: string): FlowNode => {
    const id = `${column}:${key}`;
    let n = nodes.get(id);
    if (!n) {
      const label = key === other ? names.other : column === 0 ? names.application(key) : column === 1 ? names.route(key) : names.provider(key);
      const state: NodeState = column === 2 ? (key === "" ? "unserved" : key === other ? "ok" : states(key)) : "ok";
      n = { id, column, key, label, requests: 0, errors: 0, state, y: 0, height: 0 };
      nodes.set(id, n);
    }
    return n;
  };
  const links: FlowLink[] = [];
  const link = (e: Edge, from: Column, to: Column) => {
    const source = node(from, e.from);
    const target = node(to, e.to);
    links.push({ id: `${source.id}>${target.id}`, source, target, requests: e.requests, errors: e.errors, sy: 0, ty: 0, width: 0 });
  };
  left.forEach((e) => link(e, 0, 1));
  right.forEach((e) => link(e, 1, 2));
  // A node's traffic is the larger of what enters and what leaves it:
  // a request can fail before it reaches a provider, or the two
  // summaries can be read a moment apart.
  for (const n of nodes.values()) {
    const into = links.filter((l) => l.target === n);
    const out = links.filter((l) => l.source === n);
    const pick = into.reduce((s, l) => s + l.requests, 0) >= out.reduce((s, l) => s + l.requests, 0) ? into : out;
    n.requests = pick.reduce((s, l) => s + l.requests, 0);
    n.errors = pick.reduce((s, l) => s + l.errors, 0);
  }
  const total = [...nodes.values()].filter((n) => n.column === 0).reduce((s, n) => s + n.requests, 0);
  return { nodes: [...nodes.values()], links, total };
}

// layout places the nodes of each column top to bottom, busiest first
// and "other" last, scaled so the fullest column fills the height, and
// stacks each node's bands in the order of the nodes they join, so they
// do not cross where they leave or enter it.
export function layout(flow: Flow, height: number, gap = 10, min = 2): Flow {
  const columns = ([0, 1, 2] as Column[]).map((c) =>
    flow.nodes.filter((n) => n.column === c).sort((a, b) => Number(a.key === other) - Number(b.key === other) || Number(a.state === "unserved") - Number(b.state === "unserved") || b.requests - a.requests || a.label.localeCompare(b.label)),
  );
  const scale = Math.min(...columns.filter((c) => c.length).map((c) => (height - gap * (c.length - 1)) / Math.max(1, c.reduce((s, n) => s + n.requests, 0))));
  for (const c of columns) {
    const used = c.reduce((s, n) => s + Math.max(min, n.requests * scale), 0) + gap * (c.length - 1);
    let y = Math.max(0, (height - used) / 2);
    for (const n of c) {
      n.y = y;
      n.height = Math.max(min, n.requests * scale);
      y += n.height + gap;
    }
  }
  const out = new Map<FlowNode, number>();
  const into = new Map<FlowNode, number>();
  const bySource = [...flow.links].sort((a, b) => a.target.y - b.target.y);
  const byTarget = [...flow.links].sort((a, b) => a.source.y - b.source.y);
  for (const l of flow.links) l.width = Math.max(1, l.requests * scale);
  for (const l of bySource) {
    const o = out.get(l.source) ?? 0;
    l.sy = l.source.y + o + l.width / 2;
    out.set(l.source, o + l.width);
  }
  for (const l of byTarget) {
    const o = into.get(l.target) ?? 0;
    l.ty = l.target.y + o + l.width / 2;
    into.set(l.target, o + l.width);
  }
  return flow;
}

// failingShare is the share of a node's or a band's requests that failed.
export function failingShare(x: { requests: number; errors: number }): number {
  return x.requests ? x.errors / x.requests : 0;
}
