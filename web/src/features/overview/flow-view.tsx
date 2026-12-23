import { Button } from "@luminyra/console/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@luminyra/console/ui/table";
import { useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import { motion, useReducedMotion } from "motion/react";
import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

import { type Flow, type FlowLink, type FlowNode, failing, failingShare, layout, other } from "@/lib/flow";
import { count, percent } from "@/lib/format";

const nodeWidth = 8;
const gap = 16;
const ease = [0.22, 1, 0.36, 1] as const;

// useWidth follows an element's width.
function useWidth<T extends HTMLElement>(): [React.RefObject<T | null>, number] {
  const ref = useRef<T>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => setWidth(Math.round(e.contentRect.width)));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, width];
}

const isFailing = (x: { requests: number; errors: number }) => failingShare(x) >= failing;

// FlowView draws where the range's requests went: from applications
// through routes to the providers that served them, each band as wide as
// its traffic. Bands where at least 5% failed, providers that are off and
// requests no provider served are drawn in the alert color. Below 640
// pixels, or when asked, it is a table.
export function FlowView({ flow, view }: { flow: Flow; view: "flow" | "table" }) {
  const [ref, width] = useWidth<HTMLDivElement>();
  const narrow = width > 0 && width < 640;
  return (
    <div ref={ref} className="min-h-40">
      {width > 0 && (view === "table" || narrow ? <FlowTable flow={flow} /> : <FlowChart flow={flow} width={width} />)}
    </div>
  );
}

function FlowChart({ flow, width }: { flow: Flow; width: number }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const still = useReducedMotion() ?? false;
  const titleId = useId();
  const [active, setActive] = useState<string | null>(null);
  const [tip, setTip] = useState<{ x: number; y: number; link: FlowLink } | null>(null);
  const most = Math.max(...[0, 1, 2].map((c) => flow.nodes.filter((n) => n.column === c).length));
  const height = Math.min(420, Math.max(240, most * 44));
  const top = 28;
  const f = layout(flow, height, gap);
  const label = width >= 960 ? 180 : 140;
  const xs = [label, Math.round((width - nodeWidth) / 2), width - label - nodeWidth];
  const touches = (l: FlowLink) => active !== null && (l.source.id === active || l.target.id === active);
  const open = (n: FlowNode) => {
    if (n.key === other || n.state === "unserved") return;
    if (n.column === 0) void navigate({ to: "/applications" });
    else if (n.column === 1) void navigate({ to: "/routes/$name", params: { name: n.key } });
    else void navigate({ to: "/providers/$name", params: { name: n.key } });
  };
  const headings = [t("overview.flow.applications"), t("overview.flow.routes"), t("overview.flow.providers")];
  const apps = f.nodes.filter((n) => n.column === 0).length;
  const routes = f.nodes.filter((n) => n.column === 1).length;
  const providers = f.nodes.filter((n) => n.column === 2).length;

  return (
    <div className="relative">
      <svg width={width} height={height + top} role="group" aria-labelledby={titleId} className="block overflow-visible">
        <title id={titleId}>{t("overview.flow.summary", { requests: count(f.total), apps, routes, providers })}</title>
        {headings.map((h, c) => (
          <text key={h} x={c === 0 ? xs[0] + nodeWidth : c === 1 ? xs[1] + nodeWidth / 2 : xs[2]} y={12} textAnchor={c === 0 ? "end" : c === 1 ? "middle" : "start"} className="fill-muted-foreground text-xs">
            {h}
          </text>
        ))}
        <g transform={`translate(0 ${top})`}>
          <g fill="none">
            {f.links.map((l, i) => {
              const x0 = xs[l.source.column] + nodeWidth;
              const x1 = xs[l.target.column];
              const mid = (x0 + x1) / 2;
              const bad = isFailing(l) || l.target.state === "unserved" || l.target.state === "off";
              const lit = touches(l);
              return (
                <motion.path
                  key={l.id}
                  d={`M${x0},${l.sy}C${mid},${l.sy} ${mid},${l.ty} ${x1},${l.ty}`}
                  stroke={bad ? "var(--destructive)" : "var(--flow)"}
                  strokeWidth={l.width}
                  initial={still ? false : { pathLength: 0, opacity: 0 }}
                  animate={{ pathLength: 1, opacity: active === null ? (bad ? 0.5 : 0.28) : lit ? (bad ? 0.75 : 0.55) : 0.08 }}
                  transition={{ pathLength: { duration: 0.7, ease, delay: l.source.column * 0.35 + i * 0.01 }, opacity: { duration: active === null && !tip ? 0.6 : 0.15 } }}
                  onPointerMove={(e) => {
                    const box = (e.currentTarget.ownerSVGElement as SVGSVGElement).getBoundingClientRect();
                    setTip({ x: e.clientX - box.left, y: e.clientY - box.top, link: l });
                  }}
                  onPointerLeave={() => setTip(null)}
                />
              );
            })}
          </g>
          {f.nodes.map((n) => {
            const x = xs[n.column];
            const off = n.state === "off" || n.state === "unserved";
            const anchor = n.column === 0 ? "end" : "start";
            const tx = n.column === 0 ? x - 8 : x + nodeWidth + 8;
            const linkable = n.key !== other && n.state !== "unserved";
            return (
              <g
                key={n.id}
                tabIndex={0}
                role={linkable ? "link" : "img"}
                aria-label={t("overview.flow.node", { name: n.label, requests: count(n.requests), failed: percent(n.errors, n.requests) }) + (off ? `, ${n.state === "off" ? t("common.off") : t("overview.flow.unserved")}` : "")}
                className={cn("outline-none", linkable && "cursor-pointer")}
                onPointerEnter={() => setActive(n.id)}
                onPointerLeave={() => setActive(null)}
                onFocus={() => setActive(n.id)}
                onBlur={() => setActive(null)}
                onClick={() => open(n)}
                onKeyDown={(e) => e.key === "Enter" && open(n)}
              >
                <motion.rect
                  x={x}
                  y={n.y}
                  width={nodeWidth}
                  height={n.height}
                  rx={2}
                  className={cn(off ? "fill-destructive" : n.state === "partial" ? "fill-warning" : "fill-foreground", active === n.id && "stroke-ring stroke-2")}
                  initial={still ? false : { scaleY: 0 }}
                  animate={{ scaleY: 1 }}
                  transition={{ duration: 0.4, ease, delay: n.column * 0.35 }}
                  style={{ transformOrigin: `${x}px ${n.y + n.height / 2}px` }}
                />
                <text x={tx} y={n.y + n.height / 2} dy="0.35em" textAnchor={anchor} className={cn("[paint-order:stroke] fill-foreground stroke-card text-[13px] [stroke-linejoin:round]", n.column === 1 ? "stroke-[7px]" : "stroke-[4px]")}>
                  <tspan className={cn(n.key === other && "fill-muted-foreground", active === n.id && "font-semibold")}>{truncate(n.label, n.column === 1 ? (width >= 960 ? 18 : 14) : width >= 960 ? 22 : 16)}</tspan>
                  <tspan dx={6} className="fill-muted-foreground text-xs tabular-nums">
                    {count(n.requests)}
                  </tspan>
                  {n.state === "off" && (
                    <tspan dx={6} className="fill-destructive text-xs font-medium">
                      {t("common.off")}
                    </tspan>
                  )}
                </text>
              </g>
            );
          })}
        </g>
      </svg>
      {tip && (
        <div className="pointer-events-none absolute z-10 min-w-48 rounded-md border bg-popover px-3 py-2 text-xs shadow-md" style={{ left: Math.min(tip.x + 12, width - 220), top: tip.y + 12 }}>
          <p className="font-medium">
            {tip.link.source.label} → {tip.link.target.label}
          </p>
          <p className="mt-1 flex justify-between gap-4 text-muted-foreground">
            <span>{t("common.requests")}</span>
            <span className="text-foreground tabular-nums">{count(tip.link.requests)}</span>
          </p>
          <p className="flex justify-between gap-4 text-muted-foreground">
            <span>{t("overview.flow.failedShare")}</span>
            <span className={cn("tabular-nums", isFailing(tip.link) ? "text-destructive" : "text-foreground")}>{percent(tip.link.errors, tip.link.requests)}</span>
          </p>
        </div>
      )}
    </div>
  );
}

// shown lists a table's bands busiest first: the eight busiest and any
// that fail, or all of them.
function shown(links: FlowLink[], all: boolean): FlowLink[] {
  const sorted = [...links].sort((a, b) => b.requests - a.requests);
  if (all) return sorted;
  return sorted.filter((l, i) => i < 8 || isFailing(l) || l.target.state === "off");
}

function truncate(s: string, n: number): string {
  return s.length > n ? `${s.slice(0, n - 1)}…` : s;
}

// FlowTable is the flow as rows, for narrow screens and screen readers:
// each band with its traffic and the share that failed.
function FlowTable({ flow }: { flow: Flow }) {
  const { t } = useTranslation();
  const [all, setAll] = useState(false);
  const sections: [string, FlowLink[]][] = [
    [t("overview.flow.appsToRoutes"), flow.links.filter((l) => l.source.column === 0)],
    [t("overview.flow.routesToProviders"), flow.links.filter((l) => l.source.column === 1)],
  ];
  return (
    <div className="flex flex-col gap-6">
      {sections.map(([title, links]) => (
        <section key={title} aria-label={title}>
          <h3 className="mb-1 text-xs font-medium text-muted-foreground">{title}</h3>
          <Table>
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead className="pl-0">{t("overview.flow.band")}</TableHead>
                <TableHead className="text-right">{t("common.requests")}</TableHead>
                <TableHead className="pr-0 text-right">{t("overview.flow.failedShare")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {shown(links, all).map((l) => (
                  <TableRow key={l.id}>
                    <TableCell className="w-full max-w-0 pl-0">
                      <span className="block truncate">{l.source.label}</span>
                      <span className={cn("block truncate text-muted-foreground", (l.target.state === "off" || l.target.state === "unserved") && "text-destructive")}>
                        <span className="sr-only">{t("overview.flow.to")} </span>
                        {l.target.label}
                        {l.target.state === "off" && ` (${t("common.off")})`}
                      </span>
                    </TableCell>
                    <TableCell className="text-right">{count(l.requests)}</TableCell>
                    <TableCell className={cn("pr-0 text-right", isFailing(l) && "font-medium text-destructive")}>{percent(l.errors, l.requests)}</TableCell>
                  </TableRow>
              ))}
            </TableBody>
          </Table>
        </section>
      ))}
      {!all && sections.some(([, links]) => shown(links, false).length < links.length) && (
        <Button variant="outline" size="sm" className="self-start" onClick={() => setAll(true)}>
          {t("overview.flow.showAll", { count: flow.links.length })}
        </Button>
      )}
    </div>
  );
}
