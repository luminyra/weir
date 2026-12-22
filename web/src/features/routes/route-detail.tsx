import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { Pencil, RefreshCw, Route as RouteIcon, Trash2, Wand2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { ErrorAlert } from "@/components/error-alert";
import { PageHeader } from "@/components/page-header";
import { PolicyName } from "@/components/policy-select";
import { RewriteEditor } from "@/components/rewrite-editor";
import { Section } from "@/components/section";
import { Traffic } from "@/components/traffic";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { api, enc, type Route } from "@/lib/api";
import { relative } from "@/lib/format";
import { routeQuery, routeStatusQuery } from "@/lib/queries";
import { useReason } from "@/lib/reasons";
import { rules, type RuleDraft, toDraft, validateRules } from "@/lib/rewrite";
import { ModelMark } from "@/components/brand";

import { isSearchMode, isStickiness, isStrategy, RouteEditor } from "./route-editor";

const page = getRouteApi("/admin/routes/$name");

// RouteDetail shows one route: its settings and targets on the left, and
// how it is doing on the right: its last two weeks of traffic and the
// state of each provider model it can send a request to now.
export function RouteDetail() {
  const { t } = useTranslation();
  const reason = useReason();
  const { name } = page.useParams();
  const navigate = useNavigate();
  const path = `/weir/v1/admin/routes/${enc(name)}`;
  const route = useQuery(routeQuery(name));
  const status = useQuery({ ...routeStatusQuery(name), select: (s) => s.status });
  const r = route.data;
  const targets = r?.targets ?? [];
  const showPriority = targets.some((x) => x.priority);
  const showWeight = targets.some((x) => x.weight);
  const live = status.data ?? [];
  const resting = live.filter((s) => !s.available).length;

  return (
    <>
      <PageHeader
        title={name}
        description={r?.description}
        actions={
          r && (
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
          )
        }
      />
      <ErrorAlert error={route.error ?? status.error} className="mb-4" />
      {route.isPending && <Skeleton className="h-40 w-full" />}
      {r && (
        <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_20rem] xl:grid-cols-[minmax(0,1fr)_22rem]">
          <div className="flex min-w-0 flex-col gap-6">
            <Section title={t("routes.settings")}>
              <dl className="grid grid-cols-[minmax(0,9rem)_1fr] gap-x-4 gap-y-2.5 text-sm">
                <dt className="text-muted-foreground">{t("routes.kind")}</dt>
                <dd>{r.kind}</dd>
                <dt className="text-muted-foreground">{t("routes.strategy")}</dt>
                <dd>{isStrategy(r.strategy) ? t(`routes.strategies.${r.strategy}`) : r.strategy}</dd>
                <dt className="text-muted-foreground">{t("routes.queue")}</dt>
                <dd>{r.queue_limit ? t("routes.queueValue", { limit: r.queue_limit, wait: r.queue_wait_ms ?? 0 }) : t("common.off")}</dd>
                <dt className="text-muted-foreground">{t("routes.stickiness")}</dt>
                <dd>{isStickiness(r.stickiness) ? t(`routes.stickinesses.${r.stickiness}`) : r.stickiness}</dd>
                <dt className="text-muted-foreground">{t("providers.webSearch")}</dt>
                <dd>{isSearchMode(r.web_search) ? t(`routes.webSearchModes.${r.web_search}`) : t("routes.webSearchInherit")}</dd>
                <dt className="text-muted-foreground">{t("safety.policy")}</dt>
                <dd>
                  <PolicyName id={r.safety_policy} />
                </dd>
                <dt className="text-muted-foreground">{t("routes.rewriteRules")}</dt>
                <dd>{r.rewrite?.length ? t("routes.rules", { count: r.rewrite.length }) : t("common.none")}</dd>
              </dl>
            </Section>
            <Section flush title={t("routes.targets")} description={t("routes.targetsNote")}>
                <Table>
                  <TableHeader className="max-sm:hidden">
                    <TableRow className="border-y hover:bg-transparent">
                      <TableHead className="h-11 pl-6 text-xs font-medium text-muted-foreground">{t("routes.target")}</TableHead>
                      {showPriority && <TableHead className="h-11 text-right text-xs font-medium text-muted-foreground">{t("routes.priority")}</TableHead>}
                      {showWeight && <TableHead className="h-11 pr-6 text-right text-xs font-medium text-muted-foreground">{t("routes.weight")}</TableHead>}
                    </TableRow>
                  </TableHeader>
                  <TableBody className="max-sm:border-t">
                    {targets.map((x, i) => (
                      <TableRow key={i}>
                        <TableCell className="py-3 pl-6 max-sm:pr-4 max-sm:pl-4">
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
                          {(showPriority || showWeight) && (
                            <span className="mt-1 flex gap-3 pl-6 text-xs text-muted-foreground tabular-nums sm:hidden">
                              {showPriority && <span>{t("routes.priority")} {x.priority ?? 0}</span>}
                              {showWeight && <span>{t("routes.weight")} {x.weight ?? "—"}</span>}
                            </span>
                          )}
                        </TableCell>
                        {showPriority && <TableCell className="py-3 text-right max-sm:hidden tabular-nums">{x.priority ?? 0}</TableCell>}
                        {showWeight && <TableCell className="py-3 pr-6 text-right max-sm:hidden tabular-nums">{x.weight ?? "—"}</TableCell>}
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
            </Section>
          </div>
          <aside className="order-first flex flex-col gap-6 lg:sticky lg:top-20 lg:order-none" aria-label={t("routes.liveStatus")}>
            <Card size="sm">
              <CardHeader>
                <CardTitle>{t("routes.liveStatus")}</CardTitle>
                <CardAction>
                  <Button size="icon-sm" variant="ghost" aria-label={t("common.refresh")} disabled={status.isFetching} onClick={() => void status.refetch()}>
                    <RefreshCw className={status.isFetching ? "animate-spin" : undefined} />
                  </Button>
                </CardAction>
              </CardHeader>
              <CardContent className="flex flex-col gap-5">
                <Traffic by="route" name={r.name} />
                <Separator />
                <div className="flex items-baseline justify-between gap-2">
                  <h3 className="text-sm font-medium">{t("routes.providerModels")}</h3>
                  {status.data && <span className={resting ? "text-xs text-warning" : "text-xs text-muted-foreground"}>{resting ? t("routes.restingCount", { count: resting }) : t("routes.allAvailable")}</span>}
                </div>
                {status.isPending ? (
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
                                {[s.unavailable_reason && reason(s.unavailable_reason), s.cooling_until && t("routes.until", { when: relative(s.cooling_until) })].filter(Boolean).join(" · ")}
                              </span>
                            )}
                            {s.rate_limited && <span>{t("routes.rateLimited")}</span>}
                          </p>
                        )}
                      </li>
                    ))}
                  </ul>
                )}
              </CardContent>
            </Card>
          </aside>
        </div>
      )}
    </>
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
