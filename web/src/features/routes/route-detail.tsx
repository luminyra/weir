import { zodResolver } from "@hookform/resolvers/zod";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, useNavigate } from "@tanstack/react-router";
import { Braces, Pencil, RefreshCw, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { BackLink } from "@/components/back-link";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { api, enc, type Route, type TargetStatus } from "@/lib/api";
import { relative } from "@/lib/format";
import { json } from "@/lib/schemas";

import { isStickiness, isStrategy, RouteEditor } from "./route-editor";

const page = getRouteApi("/admin/routes/$name");

// RouteDetail shows one route's settings and how each of its targets is
// doing now.
export function RouteDetail() {
  const { t } = useTranslation();
  const { name } = page.useParams();
  const navigate = useNavigate();
  const path = `/weir/v1/admin/routes/${enc(name)}`;
  const route = useQuery({ queryKey: ["route", name], queryFn: () => api.get<Route>(path) });
  const status = useQuery({ queryKey: ["route-status", name], queryFn: () => api.get<{ status: TargetStatus[] }>(`${path}/status`).then((s) => s.status ?? []) });
  const r = route.data;

  const col = columns<TargetStatus>();
  const cols = col.columns([
    col.display({ id: "model", header: t("routes.providerModel"), cell: ({ row: { original: s } }) => <code className="font-mono text-[13px]">{`${s.provider}/${s.model}`}</code> }),
    col.display({ id: "credential", header: t("common.credential"), cell: ({ row: { original: s } }) => <span className="whitespace-nowrap">{s.credential ?? "—"}</span> }),
    col.display({ id: "via", header: t("routes.via"), cell: ({ row: { original: s } }) => <span className="text-muted-foreground">{s.via?.join(" → ") ?? ""}</span> }),
    col.display({ id: "priority", header: t("routes.priority"), meta: { align: "right" }, cell: ({ row: { original: s } }) => s.priority ?? 0 }),
    col.display({ id: "weight", header: t("routes.weight"), meta: { align: "right" }, cell: ({ row: { original: s } }) => s.weight ?? "—" }),
    col.display({ id: "ttft", header: t("usage.firstToken"), meta: { align: "right" }, cell: ({ row: { original: s } }) => (s.ttft_ms ? `${s.ttft_ms} ms` : "—") }),
    col.display({ id: "tps", header: t("routes.tokensPerSecond"), meta: { align: "right" }, cell: ({ row: { original: s } }) => (s.tokens_per_second ? s.tokens_per_second.toFixed(0) : "—") }),
    col.display({
      id: "state",
      header: t("common.state"),
      cell: ({ row: { original: s } }) =>
        s.available ? (
          <Badge variant="success">{t("routes.available")}</Badge>
        ) : (
          <span className="flex flex-wrap items-center gap-2">
            <Badge variant="warning">{t("routes.resting")}</Badge>
            <span className="text-xs text-muted-foreground">{[s.rate_limited && t("routes.rateLimited"), s.cooling_until && t("routes.until", { when: relative(s.cooling_until) })].filter(Boolean).join(" · ")}</span>
          </span>
        ),
    }),
  ]);

  return (
    <>
      <PageHeader
        title={name}
        description={<BackLink to="/routes">{t("routes.all")}</BackLink>}
        actions={
          r && (
            <>
              <RouteEditor
                route={r}
                trigger={
                  <Button variant="outline">
                    <Pencil />
                    {t("common.edit")}
                  </Button>
                }
              />
              <RouteJSON route={r} path={path} />
              <ConfirmDialog
                trigger={
                  <Button variant="destructive">
                    <Trash2 />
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
        <div className="flex flex-col gap-4">
          <Card>
            <CardHeader>
              <CardTitle>{t("routes.settings")}</CardTitle>
            </CardHeader>
            <CardContent>
              <dl className="grid grid-cols-[minmax(0,9rem)_1fr] gap-x-4 gap-y-2 text-sm">
                <dt className="text-muted-foreground">{t("routes.kind")}</dt>
                <dd>{r.kind}</dd>
                <dt className="text-muted-foreground">{t("routes.strategy")}</dt>
                <dd>{isStrategy(r.strategy) ? t(`routes.strategies.${r.strategy}`) : r.strategy}</dd>
                <dt className="text-muted-foreground">{t("routes.queue")}</dt>
                <dd>{r.queue_limit ? t("routes.queueValue", { limit: r.queue_limit, wait: r.queue_wait_ms ?? 0 }) : t("common.off")}</dd>
                <dt className="text-muted-foreground">{t("routes.stickiness")}</dt>
                <dd>{isStickiness(r.stickiness) ? t(`routes.stickinesses.${r.stickiness}`) : r.stickiness}</dd>
                {r.description && (
                  <>
                    <dt className="text-muted-foreground">{t("common.description")}</dt>
                    <dd>{r.description}</dd>
                  </>
                )}
                <dt className="text-muted-foreground">{t("routes.rewriteRules")}</dt>
                <dd>{r.rewrite?.length ?? 0}</dd>
              </dl>
            </CardContent>
          </Card>
          <Card className="pb-0">
            <CardHeader>
              <CardTitle>{t("routes.liveStatus")}</CardTitle>
              <CardAction>
                <Button size="sm" variant="outline" disabled={status.isFetching} onClick={() => void status.refetch()}>
                  <RefreshCw className={status.isFetching ? "animate-spin" : undefined} />
                  {t("common.refresh")}
                </Button>
              </CardAction>
            </CardHeader>
            <div className="border-t">
              <DataTable columns={cols} rowId={(s) => `${s.provider}/${s.model}/${s.credential ?? ""}/${s.via?.join(">") ?? ""}`} data={status.data} loading={status.isPending} />
            </div>
          </Card>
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
          <Braces />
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
