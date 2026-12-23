import type { Route, Target } from "./api";

// Aim is a target of a route as weir weighs it: in which turn it is tried, 0
// first, and what share of the turn's requests it takes, where the strategy
// shares them by weight.
export interface Aim {
  target: Target;
  turn: number;
  share?: number;
}

// aims puts a route's targets in the order weir tries them. By priority, the
// highest is first and the rest wait for it to fail; every other strategy
// picks among all of them. Within a turn the priority and weighted strategies
// share by weight, where no weight counts as 1.
export function aims(route: Pick<Route, "strategy" | "targets">): Aim[] {
  const ranked = (route.strategy || "priority") === "priority";
  const turns = ranked ? [...new Set(route.targets.map((x) => x.priority ?? 0))].sort((a, b) => b - a) : [0];
  const turnOf = (x: Target) => (ranked ? turns.indexOf(x.priority ?? 0) : 0);
  const weight = (x: Target) => Math.max(x.weight ?? 0, 1);
  return route.targets
    .map((target, i) => {
      const turn = turnOf(target);
      const all = route.targets.filter((x) => turnOf(x) === turn).reduce((n, x) => n + weight(x), 0);
      return { target, turn, i, ...(ranked || route.strategy === "weighted" ? { share: weight(target) / all } : {}) };
    })
    .sort((a, b) => a.turn - b.turn || (b.share ?? 0) - (a.share ?? 0) || a.i - b.i)
    .map(({ i: _i, ...a }) => a);
}
