import { AppMark } from "@luminyra/console/app-mark";
import { EntityIcon } from "@luminyra/console/entity-icon";
import { Facts } from "@luminyra/console/facts";
import { FlowGraph, FlowKey, type FlowLink, type FlowNode, type FlowTone } from "@luminyra/console/flow-graph";
import { Button } from "@luminyra/console/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@luminyra/console/ui/table";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { ArrowRight, Ellipsis, TriangleAlert } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { ProviderIcon } from "@/components/provider-icon";
import { color } from "@luminyra/console/lib/chart-colors";
import { RouteMark } from "@/components/route-mark";
import { useAppMark } from "@/lib/app-mark";
import { type Flow, type FlowLink as Band, type FlowNode as Place, failing, failingShare, other } from "@/lib/flow";
import { count, percent } from "@/lib/format";

const isFailing = (x: { requests: number; errors: number }) => failingShare(x) >= failing;

// FlowView draws where the range's requests went: from applications through
// routes to the providers that served them, each band as wide as its traffic.
// A provider's bands wear its color, the one it has in the chart below; bands
// where at least 5% failed, providers that are off and requests nobody served
// wear the alert's.
export function FlowView({ flow, slot, range }: { flow: Flow; slot: Map<string, number>; range: { from: string; to: string } }) {
  const { t } = useTranslation();
  const titles = [t("overview.flow.applications"), t("overview.flow.routes"), t("overview.flow.providers")];
  const places = useMemo(() => new Map(flow.nodes.map((n) => [n.id, n])), [flow]);

  const nodes = useMemo(
    () =>
      flow.nodes.map((n): FlowNode => {
        const failed = isFailing(n);
        const tone: FlowTone = n.state === "off" || n.state === "unserved" ? "bad" : failed || n.state === "partial" ? "warn" : "ok";
        const failedText = t("overview.flow.failedOf", { share: percent(n.errors, n.requests) });
        return {
          id: n.id,
          column: n.column,
          label: n.label,
          sub: t("overview.flow.requests", { count: n.requests, value: count(n.requests) }),
          tone,
          state: n.state === "off" ? t("common.off") : n.state === "unserved" ? t("overview.flow.unservedNote") : n.state === "partial" && !failed ? t("overview.flow.partial") : failed ? failedText : undefined,
          icon: <PlaceIcon place={n} slot={slot} />,
          value: percent(n.requests, flow.total),
        };
      }),
    [flow, slot, t],
  );
  const links = useMemo(
    () =>
      flow.links.map((l): FlowLink => {
        const at = slot.get(l.target.key);
        return {
          from: l.source.id,
          to: l.target.id,
          value: l.requests,
          tone: isFailing(l) || l.target.state === "unserved" || l.target.state === "off" ? "bad" : "ok",
          color: l.target.column === 2 ? color(at ?? -1) : "var(--chart-other)",
          tip: (
            <>
              <span className="font-medium tabular-nums">{t("overview.flow.requests", { count: l.requests, value: count(l.requests) })}</span>
              <span className={cn("tabular-nums", isFailing(l) && "text-destructive")}>{t("overview.flow.failedOf", { share: percent(l.errors, l.requests) })}</span>
            </>
          ),
        };
      }),
    [flow, slot, t],
  );

  return (
    <FlowGraph
      label={t("overview.flow.summary", { requests: count(flow.total), apps: flow.nodes.filter((n) => n.column === 0).length, routes: flow.nodes.filter((n) => n.column === 1).length, providers: flow.nodes.filter((n) => n.column === 2).length })}
      columns={titles.map((title) => ({ title }))}
      nodes={nodes}
      links={links}
      search={t("overview.flow.search")}
      filters={[{ id: "broken", label: t("overview.flow.problems"), icon: <TriangleAlert />, test: (n) => n.tone === "bad" || n.tone === "warn" }]}
      table={(kept) => <FlowTable slot={slot} links={flow.links.filter((l) => kept.has(l.source.id) && kept.has(l.target.id))} />}
      detail={(n) => {
        const p = places.get(n.id);
        return p && <Detail place={p} range={range} total={flow.total} />;
      }}
      legend={
        <>
          <FlowKey color="var(--chart-1)" width={5}>
            {t("overview.flow.legendWidth")}
          </FlowKey>
          <FlowKey color="var(--destructive)" dashed>
            {t("overview.flow.broken")}
          </FlowKey>
        </>
      }
    />
  );
}

function PlaceIcon({ place: n, slot }: { place: Place; slot: Map<string, number> }) {
  const { mark } = useAppMark();
  if (n.key === other) return <EntityIcon kind="route" mark={<Ellipsis />} />;
  if (n.state === "unserved") return <EntityIcon kind="provider" mark={<TriangleAlert className="text-destructive" />} />;
  if (n.column === 0) return n.key ? <AppMark {...mark({ id: n.key, name: n.label })} size="sm" beside className="rounded-md" /> : <EntityIcon kind="application" />;
  if (n.column === 1) return <RouteMark name={n.key} />;
  return <ProviderIcon provider={n.key} color={color(slot.get(n.key) ?? -1)} />;
}

// Detail is a node's traffic and the way on to it.
function Detail({ place: n, range, total }: { place: Place; range: { from: string; to: string }; total: number }) {
  const { t } = useTranslation();
  const go = "justify-between";
  return (
    <>
      <Facts
        align="end"
        items={[
          [t("common.requests"), <span className="tabular-nums">{count(n.requests)}</span>],
          [t("overview.flow.ofAll"), <span className="tabular-nums">{percent(n.requests, total)}</span>],
          [t("overview.flow.failedShare"), <span className={cn("tabular-nums", isFailing(n) && "font-medium text-destructive")}>{percent(n.errors, n.requests)}</span>],
          n.state === "off" && [t("overview.flow.state"), <span className="text-destructive">{t("common.off")}</span>],
        ]}
      />
      {n.state === "unserved" ? (
        <Button size="sm" variant="outline" className={go} nativeButton={false} render={<Link to="/usage" search={{ ...range, view: "requests" }} />}>
          {t("overview.flow.seeRequests")}
          <ArrowRight />
        </Button>
      ) : n.key === other ? null : n.column === 0 ? (
        <Button size="sm" variant="outline" className={go} nativeButton={false} render={<Link to="/usage" search={{ ...range, application: n.key, by: "route" }} />}>
          {t("overview.flow.seeUsage")}
          <ArrowRight />
        </Button>
      ) : (
        n.key && (
          <Button size="sm" variant="outline" className={go} nativeButton={false} render={n.column === 1 ? <Link to="/routes/$name" params={{ name: n.key }} /> : <Link to="/providers/$name" params={{ name: n.key }} />}>
            {t(n.column === 1 ? "overview.flow.openRoute" : "overview.fix.provider")}
            <ArrowRight />
          </Button>
        )
      )}
    </>
  );
}

// few is how many bands a section of the table shows at first.
const few = 6;

// FlowTable is the flow as rows, for narrow screens and for who prefers them:
// each band with its traffic and the share that failed.
function FlowTable({ links, slot }: { links: Band[]; slot: Map<string, number> }) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-col gap-4 py-4">
      <Bands title={t("overview.flow.appsToRoutes")} links={links.filter((l) => l.source.column === 0)} slot={slot} />
      <Bands title={t("overview.flow.routesToProviders")} links={links.filter((l) => l.source.column === 1)} slot={slot} />
    </div>
  );
}

function Bands({ title, links, slot }: { title: string; links: Band[]; slot: Map<string, number> }) {
  const { t } = useTranslation();
  const [all, setAll] = useState(false);
  // Those that fail come first: they are what the table is searched for.
  const sorted = [...links].sort((a, b) => Number(isFailing(b)) - Number(isFailing(a)) || b.requests - a.requests);
  return (
    <section aria-label={title}>
      <h3 className="mb-1 px-4 text-xs font-medium text-muted-foreground sm:px-5">{title}</h3>
      <Table>
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            <TableHead className="pl-4 sm:pl-5">{t("overview.flow.band")}</TableHead>
            <TableHead className="text-right">{t("common.requests")}</TableHead>
            <TableHead className="pr-4 text-right sm:pr-5">{t("overview.flow.failedShare")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {(all ? sorted : sorted.slice(0, few)).map((l) => (
            <TableRow key={l.id}>
              <TableCell className="w-full max-w-0 pl-4 sm:pl-5">
                <span className="flex min-w-0 items-center gap-2 max-sm:flex-col max-sm:items-start max-sm:gap-1">
                  <span className="flex max-w-full min-w-0 items-center gap-2">
                    <PlaceIcon place={l.source} slot={slot} />
                    <span className="truncate">{l.source.label}</span>
                  </span>
                  <ArrowRight className="size-4 shrink-0 text-muted-foreground max-sm:hidden" aria-hidden="true" />
                  <span className="sr-only">{t("overview.flow.to")} </span>
                  <span className={cn("flex max-w-full min-w-0 items-center gap-2 text-muted-foreground max-sm:pl-4", (l.target.state === "off" || l.target.state === "unserved") && "text-destructive")}>
                    <PlaceIcon place={l.target} slot={slot} />
                    <span className="truncate">
                      {l.target.label}
                      {l.target.state === "off" && ` (${t("common.off")})`}
                    </span>
                  </span>
                </span>
              </TableCell>
              <TableCell className="text-right">{count(l.requests)}</TableCell>
              <TableCell className={cn("pr-4 text-right sm:pr-5", isFailing(l) && "font-medium text-destructive")}>{percent(l.errors, l.requests)}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      {!all && links.length > few && (
        <Button size="sm" variant="ghost" className="mt-1 ml-1.5 text-link sm:ml-2.5" onClick={() => setAll(true)}>
          {t("overview.flow.showAll", { count: links.length })}
        </Button>
      )}
    </section>
  );
}
