import { zodResolver } from "@hookform/resolvers/zod";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { Braces, Pencil, RefreshCw, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { Section } from "@/components/section";
import { Traffic } from "@/components/traffic";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { api, enc, type Route, type TargetStatus } from "@/lib/api";
import { relative } from "@/lib/format";
import { useReason } from "@/lib/reasons";
import { json } from "@/lib/schemas";

import { isStickiness, isStrategy, RouteEditor } from "./route-editor";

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
  const route = useQuery({ queryKey: ["route", name], queryFn: () => api.get<Route>(path) });
  const status = useQuery({ queryKey: ["route-status", name], queryFn: () => api.get<{ status: TargetStatus[] }>(`${path}/status`).then((s) => s.status ?? []) });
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
              <RouteJSON route={r} path={path} />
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
        <div className="grid items-start gap-10 lg:grid-cols-[minmax(0,1fr)_21rem] lg:gap-8 xl:grid-cols-[minmax(0,1fr)_23rem]">
          <div className="flex min-w-0 flex-col gap-10">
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
                <dt className="text-muted-foreground">{t("routes.rewriteRules")}</dt>
                <dd>{r.rewrite?.length ? t("routes.rules", { count: r.rewrite.length }) : t("common.none")}</dd>
              </dl>
            </Section>
            <Section title={t("routes.targets")} description={t("routes.targetsNote")}>
              <Card className="py-0">
                <Table>
                  <TableHeader>
                    <TableRow className="hover:bg-transparent">
                      <TableHead className="h-9 pl-4 text-xs font-medium text-muted-foreground">{t("routes.target")}</TableHead>
                      {showPriority && <TableHead className="h-9 text-right text-xs font-medium text-muted-foreground">{t("routes.priority")}</TableHead>}
                      {showWeight && <TableHead className="h-9 pr-4 text-right text-xs font-medium text-muted-foreground">{t("routes.weight")}</TableHead>}
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {targets.map((x, i) => (
                      <TableRow key={i}>
                        <TableCell className="py-2 pl-4">
                          {x.route ? (
                            <Link to="/routes/$name" params={{ name: x.route }} className="font-medium text-link hover:underline">
                              {t("routes.toRoute", { name: x.route })}
                            </Link>
                          ) : (
                            <span>
                              <Link to="/providers/$name" params={{ name: x.provider ?? "" }} className="text-muted-foreground hover:text-foreground hover:underline">
                                {x.provider}
                              </Link>
                              <span className="text-muted-foreground"> / </span>
                              <span className="font-medium">{x.model}</span>
                            </span>
                          )}
                        </TableCell>
                        {showPriority && <TableCell className="py-2 text-right tabular-nums">{x.priority ?? 0}</TableCell>}
                        {showWeight && <TableCell className="py-2 pr-4 text-right tabular-nums">{x.weight ?? "—"}</TableCell>}
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </Card>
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
                          <span className="min-w-0 text-sm">
                            <span className="font-medium break-all">{s.model}</span>
                            <span className="block text-xs text-muted-foreground">{[s.provider, s.credential].filter(Boolean).join(" / ")}</span>
                          </span>
                          {s.available ? <Badge variant="success">{t("routes.available")}</Badge> : <Badge variant="warning">{t("routes.resting")}</Badge>}
                        </div>
                        {(s.via?.length || s.ttft_ms || s.tokens_per_second || !s.available) && (
                          <p className="flex flex-wrap gap-x-3 text-xs text-muted-foreground tabular-nums">
                            {s.via?.length ? <span>{t("routes.viaRoutes", { via: s.via.join(" → ") })}</span> : null}
                            {s.ttft_ms ? <span>{t("routes.ttftValue", { value: s.ttft_ms })}</span> : null}
                            {s.tokens_per_second ? <span>{t("routes.tpsValue", { value: s.tokens_per_second.toFixed(0) })}</span> : null}
                            {s.unavailable_reason && <span>{reason(s.unavailable_reason)}</span>}
                            {s.rate_limited && <span>{t("routes.rateLimited")}</span>}
                            {s.cooling_until && <span>{t("routes.until", { when: relative(s.cooling_until) })}</span>}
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

const jsonSchema = z.object({ route: json });

const editable = (r: Route) =>
  JSON.stringify({ description: r.description ?? "", strategy: r.strategy, stickiness: r.stickiness, queue_limit: r.queue_limit ?? 0, queue_wait_ms: r.queue_wait_ms ?? 0, targets: r.targets, rewrite: r.rewrite ?? [] }, null, 2);

// RouteJSON edits a route as JSON, rewrite rules included.
function RouteJSON({ route, path }: { route: Route; path: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(jsonSchema), defaultValues: { route: editable(route) } });
  return (
    <FormDialog
      form={form}
      trigger={
        <Button variant="outline">
          <Braces data-icon="inline-start" />
          {t("routes.editJSON")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset({ route: editable(route) });
        setOpen(next);
      }}
      wide
      title={t("routes.editJSONTitle")}
      description={t("routes.editJSONNote")}
      onSubmit={(v) => api.patch(path, v.route)}
    >
      <FormField control={form.control} name="route" label="JSON">
        {(field) => <Textarea {...field} spellCheck={false} className="min-h-80 font-mono text-[13px]" />}
      </FormField>
    </FormDialog>
  );
}
