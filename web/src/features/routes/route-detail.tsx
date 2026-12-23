import { BarList } from "@luminyra/console/charts/bar-list";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { DetailError, DetailHeader, DetailHeaderSkeleton } from "@luminyra/console/detail-header";
import { Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "@luminyra/console/ui/dialog";
import { Separator } from "@luminyra/console/ui/separator";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { Spinner } from "@luminyra/console/ui/spinner";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@luminyra/console/ui/table";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { Pencil, RefreshCw, Route as RouteIcon, Trash2, Wand2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { ModelMark, ProviderMark } from "@/components/brand";
import { PolicyName } from "@/components/policy-select";
import { RewriteEditor } from "@/components/rewrite-editor";
import { Traffic, trafficDays } from "@/components/traffic";
import { api, enc, type Route } from "@/lib/api";
import { count, dayAfter, relative, utcDay } from "@/lib/format";
import { routeQuery, routeStatusQuery, usageQuery } from "@/lib/queries";
import { fromOf } from "@/lib/range";
import { useReason } from "@/lib/reasons";
import { rules, type RuleDraft, toDraft, validateRules } from "@/lib/rewrite";
import { aims } from "@/lib/tiers";

import { isSearchMode, isStickiness, isStrategy, RouteEditor } from "./route-editor";
import { RouteFlow, turnText } from "./route-flow";

const page = getRouteApi("/admin/routes/$name");

// RouteDetail shows one route: its settings, the way a request takes through
// its targets down to the credentials as they stand now, who served it lately
// and how fast each target is.
export function RouteDetail() {
  const { t } = useTranslation();
  const reason = useReason();
  const { name } = page.useParams();
  const navigate = useNavigate();
  const path = `/weir/v1/admin/routes/${enc(name)}`;
  const route = useQuery(routeQuery(name));
  const status = useQuery({ ...routeStatusQuery(name), select: (s) => s.status });
  const r = route.data;
  const live = status.data ?? [];
  const resting = live.filter((s) => !s.available).length;

  return (
    <>
      {route.isPending && <DetailHeaderSkeleton name={name} />}
      {r && <DetailHeader
        name={name}
        icon={RouteIcon}
        description={r.description}
        label={t("routes.settings")}
        facts={[
          [t("routes.kind"), r.kind],
          [t("routes.strategy"), isStrategy(r.strategy) ? t(`routes.strategies.${r.strategy}`) : r.strategy],
          [t("routes.queue"), r.queue_limit ? t("routes.queueValue", { limit: r.queue_limit, wait: r.queue_wait_ms ?? 0 }) : t("common.off")],
          [t("routes.stickiness"), isStickiness(r.stickiness) ? t(`routes.stickinesses.${r.stickiness}`) : r.stickiness],
          [t("providers.webSearch"), isSearchMode(r.web_search) ? t(`routes.webSearchModes.${r.web_search}`) : t("routes.webSearchInherit")],
          [t("safety.policy"), <PolicyName key="policy" id={r.safety_policy} />],
          [t("routes.rewriteRules"), r.rewrite?.length ? t("routes.rules", { count: r.rewrite.length }) : t("common.none")],
        ]}
        actions={
            <>
              <RouteEditor
                route={r}
                trigger={
                  <Button variant="outline">
                    <Pencil data-icon="inline-start" />
                    {t("common.edit")}
                  </Button>
                }
              />
              <RouteRules route={r} path={path} />
              <ConfirmDialog
                trigger={
                  <Button variant="destructive">
                    <Trash2 data-icon="inline-start" />
                    {t("common.delete")}
                  </Button>
                }
                description={t("routes.deleteConfirm", { name })}
                onConfirm={() => api.del(path)}
                onDone={() => void navigate({ to: "/routes" })}
              />
            </>
        }
      />}
      {!r && route.error && <DetailError name={name} error={route.error} />}
      {r && (
        <div className="flex flex-col gap-5">
          <Section
            flush
            title={t("routes.flow.title")}
            description={isStrategy(r.strategy || "priority") ? t(`routes.flow.notes.${(r.strategy || "priority") as "priority"}`) : undefined}
          >
            <RouteFlow routes={[r]} live={live} toolbar={false} table={() => <Targets route={r} />} />
          </Section>
          <div className="grid items-start gap-5 lg:grid-cols-2">
            <Served name={r.name} />
            <Section title={t("routes.liveStatus")}
        action={<Button size="icon-sm" variant="ghost" aria-label={t("common.refresh")} disabled={status.isFetching} onClick={() => void status.refetch()}>
                    <RefreshCw className={status.isFetching ? "animate-spin" : undefined} />
                  </Button>}>
                <div className="flex items-baseline justify-between gap-2">
                  <h3 className="text-sm font-medium">{t("routes.providerModels")}</h3>
                  {status.data && <span className={resting ? "text-xs text-warning" : "text-xs text-muted-foreground"}>{resting ? t("routes.restingCount", { count: resting }) : t("routes.allAvailable")}</span>}
                </div>
                {status.error ? (
                  <ErrorAlert error={status.error} />
                ) : status.isPending ? (
                  <Skeleton className="h-24 w-full" />
                ) : live.length === 0 ? (
                  <p className="text-sm text-muted-foreground">{t("capacity.noTargets")}</p>
                ) : (
                  <ul className="-mt-2 flex flex-col divide-y">
                    {live.map((s) => (
                      <li key={`${s.provider}/${s.model}/${s.credential ?? ""}/${s.via?.join(">") ?? ""}`} className="flex flex-col gap-1 py-2.5">
                        <div className="flex items-start justify-between gap-2">
                          <span className="flex min-w-0 items-start gap-2.5 text-sm">
                            <ModelMark model={s.model} provider={s.provider} size="xs" tile className="mt-0.5" />
                            <span className="min-w-0">
                              <span className="font-medium break-all">{s.model}</span>
                              <span className="block text-xs text-muted-foreground">{[s.provider, s.credential].filter(Boolean).join(" / ")}</span>
                            </span>
                          </span>
                          {!s.available && <Badge variant="warning">{t("routes.resting")}</Badge>}
                        </div>
                        {(s.via?.length || s.ttft_ms || s.tokens_per_second || !s.available) && (
                          <p className="flex flex-wrap gap-x-3 text-xs text-muted-foreground tabular-nums">
                            {s.via?.length ? <span>{t("routes.viaRoutes", { via: s.via.join(" → ") })}</span> : null}
                            {s.ttft_ms ? <span>{t("routes.ttftValue", { value: s.ttft_ms })}</span> : null}
                            {s.tokens_per_second ? <span>{t("routes.tpsValue", { value: s.tokens_per_second.toFixed(0) })}</span> : null}
                            {(s.unavailable_reason || s.cooling_until) && (
                              <span className="whitespace-nowrap">
                                {[s.unavailable_reason && reason(s.unavailable_reason), s.cooling_until && t("routes.until", { when: relative(s.cooling_until) })].filter(Boolean).join(t("routes.flow.and"))}
                              </span>
                            )}
                            {s.rate_limited && <span>{t("routes.rateLimited")}</span>}
                          </p>
                        )}
                      </li>
                    ))}
                  </ul>
                )}
              </Section>
          </div>
        </div>
      )}
    </>
  );
}

// Targets is the flow as rows: the targets in the order they are tried.
function Targets({ route }: { route: Route }) {
  const { t } = useTranslation();
  const list = aims(route);
  const showPriority = route.targets.some((x) => x.priority);
  const showWeight = route.targets.some((x) => x.weight);
  return (
    <Table>
      <TableHeader className="max-sm:hidden">
        <TableRow className="hover:bg-transparent">
          <TableHead className="h-11 pl-5 text-xs font-medium text-muted-foreground">{t("routes.target")}</TableHead>
          {showPriority && <TableHead className="h-11 text-right text-xs font-medium text-muted-foreground">{t("routes.priority")}</TableHead>}
          {showWeight && <TableHead className="h-11 pr-5 text-right text-xs font-medium text-muted-foreground">{t("routes.weight")}</TableHead>}
        </TableRow>
      </TableHeader>
      <TableBody>
        {list.map(({ target: x, ...aim }, i) => (
          <TableRow key={i}>
            <TableCell className="py-3 pl-5 max-sm:pr-4 max-sm:pl-4">
              {x.route ? (
                <span className="inline-flex items-center gap-2">
                  <RouteIcon className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                  <Link to="/routes/$name" params={{ name: x.route }} className="text-link hover:underline">
                    {t("routes.toRoute", { name: x.route })}
                  </Link>
                </span>
              ) : (
                <span className="inline-flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5">
                  <ModelMark model={x.model} provider={x.provider} size="sm" />
                  <Link to="/providers/$name" params={{ name: x.provider ?? "" }} className="text-muted-foreground hover:text-foreground hover:underline">
                    {x.provider}
                  </Link>
                  <span className="text-muted-foreground"> / </span>
                  <span className="font-medium">{x.model}</span>
                </span>
              )}
              <span className="mt-1 flex flex-wrap gap-x-3 pl-6 text-xs text-muted-foreground tabular-nums">
                <span>{turnText(t, { target: x, ...aim })}</span>
                {showPriority && <span className="sm:hidden">{t("routes.priority")} {x.priority ?? 0}</span>}
                {showWeight && <span className="sm:hidden">{t("routes.weight")} {x.weight ?? "—"}</span>}
              </span>
            </TableCell>
            {showPriority && <TableCell className="py-3 text-right max-sm:hidden tabular-nums">{x.priority ?? 0}</TableCell>}
            {showWeight && <TableCell className="py-3 pr-5 text-right max-sm:hidden tabular-nums">{x.weight ?? "—"}</TableCell>}
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

// Served is who took the route's requests in the last two weeks, which the
// turns and shares above only plan.
function Served({ name }: { name: string }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [from, to] = [fromOf(trafficDays), utcDay(0)];
  const q = useQuery(usageQuery({ from, to: dayAfter(to), by: "route", split: "provider" }));
  const rows = (q.data?.rows ?? []).filter((r) => r.group === name).sort((a, b) => b.requests - a.requests);
  return (
    <Section title={t("routes.flow.served")} description={t("routes.flow.servedNote", { count: trafficDays })}>
      <Traffic by="route" name={name} />
      <Separator />
      <ErrorAlert error={q.error} />
      {q.isPending ? (
        <Skeleton className="h-24 w-full" />
      ) : rows.length === 0 ? (
        !q.error && <p className="text-sm text-muted-foreground">{t("routes.flow.neverAsked")}</p>
      ) : (
        <BarList
          label={t("routes.flow.served")}
          format={(v) => count(v)}
          total={rows.reduce((n, r) => n + r.requests, 0)}
          items={rows.map((r) => {
            const label = r.split || t("overview.flow.unserved");
            return { key: r.split ?? "", name: label, label, icon: <ProviderMark provider={r.split} size="xs" tile />, value: r.requests, ...(r.split ? { onOpen: () => void navigate({ to: "/providers/$name", params: { name: r.split! } }) } : {}) };
          })}
        />
      )}
    </Section>
  );
}

// RouteRules edits a route's rewrite rules in the rule editor.
function RouteRules({ route, path }: { route: Route; path: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [drafts, setDrafts] = useState<RuleDraft[]>([]);
  const save = useMutation({
    meta: { inline: true },
    mutationFn: () => api.patch(path, { rewrite: rules(drafts) }),
    // The cache refreshes every list after a change (see main.tsx).
    onSuccess: () => {
      toast.success(t("common.saved"));
      setOpen(false);
    },
  });
  const ruleErrors = validateRules(drafts);
  const n = route.rewrite?.length ?? 0;
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (next) {
          setDrafts((route.rewrite ?? []).map(toDraft));
          save.reset();
        }
        setOpen(next);
      }}
    >
      <DialogTrigger
        render={
          <Button variant="outline">
            <Wand2 data-icon="inline-start" />
            {t("routes.rulesButton")}
            {n > 0 && <span className="rounded-full bg-primary px-1.5 text-[11px] font-semibold text-primary-foreground tabular-nums">{n}</span>}
          </Button>
        }
      />
      <DialogContent className="max-h-[90svh] grid-rows-[auto_minmax(0,1fr)_auto_auto] sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>{t("routes.rulesOf", { name: route.name })}</DialogTitle>
          <DialogDescription>{t("rewrite.routeNote")}</DialogDescription>
        </DialogHeader>
        <div className="-mx-6 overflow-y-auto px-6 py-1">
          <RewriteEditor value={drafts} onChange={setDrafts} errors={ruleErrors} />
        </div>
        <ErrorAlert error={save.error} />
        <DialogFooter>
          <DialogClose render={<Button variant="ghost" />}>{t("common.cancel")}</DialogClose>
          <Button disabled={save.isPending || Object.keys(ruleErrors).length > 0} onClick={() => save.mutate()}>
            {save.isPending && <Spinner />}
            {t("common.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
