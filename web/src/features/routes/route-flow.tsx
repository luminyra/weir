import { EntityIcon } from "@luminyra/console/entity-icon";
import { Facts } from "@luminyra/console/facts";
import { FlowGraph, FlowKey, type FlowLink, type FlowNode } from "@luminyra/console/flow-graph";
import { Button } from "@luminyra/console/ui/button";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { TFunction } from "i18next";
import { ArrowRight, TriangleAlert } from "lucide-react";
import { type ReactNode, useMemo } from "react";
import { useTranslation } from "react-i18next";

import { ModelMark } from "@/components/brand";
import { ProviderIcon } from "@/components/provider-icon";
import { color } from "@luminyra/console/lib/chart-colors";
import { RouteMark } from "@/components/route-mark";
import { trafficDays, useTraffic } from "@/components/traffic";
import type { Provider, Route, TargetStatus } from "@/lib/api";
import { count, money, percent, relative } from "@/lib/format";
import { stateOf } from "@/lib/provider-state";
import { providersQuery } from "@/lib/queries";
import { useReason } from "@/lib/reasons";
import { slots } from "@/lib/series";
import { type Aim, aims } from "@/lib/tiers";

import { isStrategy } from "./route-editor";

type Place =
  | { kind: "route"; route: Route; aims: Aim[] }
  // A route that another route sends to.
  | { kind: "nested"; name: string }
  | { kind: "model"; provider: string; model: string; users: { route: string; aim: Aim }[]; live: TargetStatus[] }
  | { kind: "provider"; name: string; provider?: Provider }
  | { kind: "credential"; provider: string; label: string; live: TargetStatus[]; off: boolean };

// RouteFlow draws where routes send what is asked of them: the name a client
// asks for, the models behind it in the order they are tried, and who serves
// each. A solid way is taken first, a dashed one when those before it fail.
// With live, the state of one route's targets, it goes on to the credentials.
export function RouteFlow({ routes, live, table, toolbar }: { routes: Route[]; live?: TargetStatus[]; table: (kept: Set<string>) => ReactNode; toolbar?: boolean }) {
  const { t } = useTranslation();
  const reason = useReason();
  const providers = useQuery(providersQuery);
  const traffic = useTraffic("route");

  const { nodes, links, places } = useMemo(() => {
    const list = providers.data ?? [];
    const known = new Map(list.map((p) => [p.name, p]));
    const slot = slots(list.map((p) => p.name));
    const hue = (provider: string) => color(slot.get(provider) ?? -1);
    const places = new Map<string, Place>();
    const nodes: FlowNode[] = [];
    const links: FlowLink[] = [];
    const add = (id: string, place: Place) => {
      if (!places.has(id)) places.set(id, place);
      return places.get(id)!;
    };
    const down = (provider?: string) => {
      const p = known.get(provider ?? "");
      return !!p && stateOf(p) === "off";
    };
    const rest = (xs: TargetStatus[]) => {
      const s = xs.find((x) => !x.available);
      return s ? [s.unavailable_reason ? reason(s.unavailable_reason) : t("routes.resting"), s.cooling_until && t("routes.until", { when: relative(s.cooling_until) })].filter(Boolean).join(t("routes.flow.and")) : undefined;
    };

    for (const route of routes) {
      const to = aims(route);
      const id = `route:${route.name}`;
      add(id, { kind: "route", route, aims: to });
      const off = to.filter((a) => !a.target.route && down(a.target.provider)).length;
      const none = off === to.length;
      const x = traffic.of(route.name);
      nodes.push({
        id,
        column: 0,
        label: route.name,
        sub: strategyText(t, route.strategy),
        icon: <RouteMark name={route.name} />,
        tone: none ? "bad" : off ? "warn" : "ok",
        state: none ? t(to.length ? "routes.flow.allOff" : "capacity.noTargets") : off ? t("routes.flow.someOff", { count: off }) : undefined,
        value: x.requests ? count(x.requests) : undefined,
      });
      for (const a of to) {
        const nested = a.target.route;
        const { provider = "", model = "" } = a.target;
        const mid = nested ? `nested:${nested}` : `model:${provider}/${model}`;
        const place = add(mid, nested ? { kind: "nested", name: nested } : { kind: "model", provider, model, users: [], live: (live ?? []).filter((s) => s.provider === provider && s.model === model) });
        if (place.kind === "model") place.users.push({ route: route.name, aim: a });
        const bad = !nested && down(provider);
        links.push({
          from: id,
          to: mid,
          value: a.turn === 0 ? (a.share ?? 1 / to.length) : 0,
          color: nested ? "var(--chart-other)" : hue(provider),
          dashed: a.turn > 0,
          tone: bad ? "bad" : "ok",
          mark: a.turn > 0 ? t("routes.flow.backup", { n: a.turn }) : a.share !== undefined && a.share < 1 ? percent(a.share, 1) : undefined,
          tip: <span className="font-medium">{bad ? t("routes.flow.targetOff") : turnText(t, a)}</span>,
        });
      }
    }
    // What is found on the way is added, so it goes over a copy.
    for (const [id, p] of Array.from(places)) {
      if (p.kind === "nested") nodes.push({ id, column: 1, label: p.name, sub: t("routes.flow.nested"), icon: <EntityIcon kind="route" /> });
      if (p.kind !== "model") continue;
      const resting = p.live.length > 0 && p.live.every((s) => !s.available);
      nodes.push({
        id,
        column: 1,
        label: p.model,
        sub: live ? turnText(t, p.users[0].aim) : t("routes.flow.usedBy", { count: p.users.length }),
        icon: <EntityIcon kind="model" mark={<ModelMark model={p.model} provider={p.provider} size="sm" />} />,
        tone: resting ? "warn" : "ok",
        state: resting ? rest(p.live) : undefined,
        keywords: p.provider,
      });
      const at = `provider:${p.provider}`;
      if (!places.has(at)) {
        const provider = known.get(p.provider);
        add(at, { kind: "provider", name: p.provider, provider });
        const state = provider ? stateOf(provider) : "ok";
        const gone = !!providers.data && !provider;
        nodes.push({
          id: at,
          column: 2,
          label: p.provider,
          sub: provider && t("routes.flow.credentials", { count: provider.credentials?.length ?? 0 }),
          icon: <ProviderIcon provider={p.provider} color={hue(p.provider)} />,
          tone: gone || state === "off" ? "bad" : state === "partial" ? "warn" : "ok",
          state: gone ? t("routes.flow.noProvider") : state === "off" ? t("common.off") : state === "partial" ? t("routes.flow.partial") : undefined,
        });
        for (const c of live ? (provider?.credentials ?? []) : []) {
          const own = live!.filter((s) => s.provider === p.provider && s.credential === c.label);
          const cid = `credential:${p.provider}/${c.id}`;
          const off = !!c.disabled || state === "off";
          add(cid, { kind: "credential", provider: p.provider, label: c.label, live: own, off });
          const why = rest(own);
          nodes.push({ id: cid, column: 3, label: c.label, sub: t("routes.flow.available"), icon: <EntityIcon kind="credential" color={hue(p.provider)} />, tone: off ? "bad" : why ? "warn" : "ok", state: off ? t("common.off") : why });
          links.push({ from: at, to: cid, value: off || why ? 0 : 1, color: hue(p.provider), tone: off ? "bad" : "ok", dashed: !!why, tip: <span className="font-medium">{off ? t("common.off") : (why ?? t("routes.flow.available"))}</span> });
        }
      }
      const users = p.users.filter((u) => u.aim.turn === 0);
      links.push({ from: id, to: at, value: users.reduce((n, u) => n + (u.aim.share ?? 0.5), 0), color: hue(p.provider), dashed: users.length === 0, tone: down(p.provider) ? "bad" : "ok", tip: <span>{t("routes.flow.usedBy", { count: p.users.length })}</span> });
    }
    return { nodes, links, places };
    // traffic.of is new every render; loading says when what it reads changed.
  }, [routes, live, providers.data, traffic.loading, reason, t]);

  return (
    <FlowGraph
      label={t("routes.flow.label")}
      columns={[{ title: t("routes.flow.asked") }, { title: t("routes.flow.models"), share: 1.25 }, { title: t("nav.pages.providers") }, ...(live ? [{ title: t("routes.flow.credentialColumn"), share: 0.9 }] : [])]}
      nodes={nodes}
      links={links}
      toolbar={toolbar}
      search={t("routes.flow.search")}
      filters={[{ id: "problems", label: t("overview.flow.problems"), icon: <TriangleAlert />, test: (n) => n.tone === "bad" || n.tone === "warn" }]}
      table={table}
      detail={(n) => {
        const p = places.get(n.id);
        return p && <Detail place={p} state={n.state} single={!!live} />;
      }}
      legend={
        <>
          <FlowKey color="var(--chart-1)" width={5}>
            {t("routes.flow.legendFirst")}
          </FlowKey>
          <FlowKey color="var(--chart-1)" dashed>
            {t("routes.flow.legendBackup")}
          </FlowKey>
          <FlowKey color="var(--destructive)" dashed>
            {t("routes.flow.legendOff")}
          </FlowKey>
        </>
      }
    />
  );
}

type T = TFunction;

function strategyText(t: T, strategy: string): string {
  const s = strategy || "priority";
  return isStrategy(s) ? t(`routes.flow.strategies.${s}`) : s;
}

// turnText says when a target is tried, and for how much.
export function turnText(t: T, { turn, share }: Aim): string {
  if (turn > 0) return t("routes.flow.backupLong", { n: turn });
  return share === undefined || share === 1 ? t("routes.flow.first") : t("routes.flow.firstShare", { share: percent(share, 1) });
}

// Detail is what is known of a node, and the way on to it.
function Detail({ place: p, state, single }: { place: Place; state?: string; single: boolean }) {
  const { t } = useTranslation();
  const traffic = useTraffic("route");
  const problem = state && <p className="text-warning">{state}</p>;
  switch (p.kind) {
    case "route": {
      const x = traffic.of(p.route.name);
      return (
        <>
          {problem}
          <Facts
            align="end"
            items={[
              [t("routes.strategy"), strategyText(t, p.route.strategy)],
              [t("traffic.requests", { count: trafficDays }), <span className="tabular-nums">{count(x.requests)}</span>],
              [t("traffic.failed"), <span className="tabular-nums">{percent(x.errors, x.requests)}</span>],
              [t("common.cost"), <span className="tabular-nums">{money(x.cost)}</span>],
            ]}
          />
          {!single && <Go to="/routes/$name" name={p.route.name} label={t("overview.flow.openRoute")} />}
        </>
      );
    }
    case "nested":
      return <Go to="/routes/$name" name={p.name} label={t("overview.flow.openRoute")} />;
    case "model": {
      const [s] = p.live;
      return (
        <>
          {problem}
          <Facts
            align="end"
            items={[
              ...p.users.map((u): [ReactNode, ReactNode] => [u.route, turnText(t, u.aim)]),
              !!s?.ttft_ms && [t("usage.firstToken"), <span className="tabular-nums">{t("routes.flow.ms", { value: count(s.ttft_ms) })}</span>],
              !!s?.tokens_per_second && [t("routes.flow.speed"), <span className="tabular-nums">{t("routes.tpsValue", { value: s.tokens_per_second.toFixed(0) })}</span>],
            ]}
          />
          <Go to="/providers/$name" name={p.provider} label={t("overview.fix.provider")} />
        </>
      );
    }
    case "provider":
      return (
        <>
          {problem}
          {p.provider?.disabled_reason && <p className="text-muted-foreground">{p.provider.disabled_reason}</p>}
          <Facts align="end" items={(p.provider?.credentials ?? []).map((c) => [c.label, c.disabled || p.provider?.disabled ? t("common.off") : t("overview.stateOn")])} />
          <Go to="/providers/$name" name={p.name} label={t("overview.fix.provider")} />
        </>
      );
    case "credential":
      return (
        <>
          {problem}
          {!state && <p className="text-muted-foreground">{t("routes.flow.available")}</p>}
          <Go to="/providers/$name" name={p.provider} label={t("overview.fix.provider")} />
        </>
      );
  }
}

function Go({ to, name, label }: { to: "/routes/$name" | "/providers/$name"; name: string; label: string }) {
  return (
    <Button size="sm" variant="outline" className="justify-between" nativeButton={false} render={<Link to={to} params={{ name }} />}>
      {label}
      <ArrowRight />
    </Button>
  );
}
