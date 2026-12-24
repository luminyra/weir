import { DataTable } from "@luminyra/console/data-table/data-table";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { Clip, When } from "@luminyra/console/when";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { RefreshCw } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { RangeSelect } from "@/components/range-select";
import { ModelMark } from "@/components/brand";
import { Activity, Failures, Latency } from "@/features/insights/panels";
import { Trends } from "@/features/usage/trends";
import { groupings, UsageView } from "@/features/usage/usage-view";
import { api, type Page, type UsageRecord } from "@/lib/api";
import { count, millis, money } from "@/lib/format";
import { appsQuery, membersQuery, projectsQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { useReason } from "@/lib/reasons";

const route = getRouteApi("/admin/usage");
const recent = "/weir/v1/admin/usage/recent";

// Usage is the usage log summed up: by one dimension, day by day, and as the
// latest requests in it.
export function Usage() {
  const { t } = useTranslation();
  const filter = route.useSearch();
  const navigate = route.useNavigate();
  const members = useQuery(membersQuery);
  const apps = useQuery(appsQuery);
  const projects = useQuery(projectsQuery);
  return (
    <>
      <PageHeader title={t("nav.pages.usage")} description={t("usage.description")} actions={<RangeSelect />} />
      <UsageView
        path="/weir/v1/admin/usage"
        groups={groupings}
        filter={filter}
        drill
        views={{
          trends: (p) => <Trends {...p} />,
          requests: ({ scope }) => (
            <>
              <div className="paired grid gap-5 lg:grid-cols-2">
                <Latency path={recent} scope={scope} />
                <Failures path={recent} scope={scope} />
              </div>
              <Activity path={recent} scope={scope} />
              <RecentRequests member={scope.member} application={scope.application} />
            </>
          ),
        }}
        names={(kind, id) => (kind === "member" ? members.data : kind === "application" ? apps.data : projects.data)?.find((x) => x.id === id)?.name}
        onFilter={(search) => navigate({ search, replace: true })}
      />
    </>
  );
}

// Cost is what a request cost, and how far to trust it when weir had to
// estimate it or cannot tell.
function Cost({ of: r }: { of: UsageRecord }) {
  const { t } = useTranslation();
  if (r.unpriced && r.cost_status !== "estimated") return <Badge variant="warning">{t("common.unpriced")}</Badge>;
  if (r.cost_status === "unknown") return <Badge variant="warning" title={t("usage.costUnknownHint")}>{t("usage.costUnknown")}</Badge>;
  if (r.cost_status !== "estimated") return money(r.cost);
  return (
    <span className="whitespace-nowrap" title={t(r.unpriced ? "usage.costFallbackHint" : r.cost_may_be_low ? "usage.costMayBeLowHint" : "usage.costEstimatedHint")}>
      {money(r.cost)}
      <span className="block text-xs text-muted-foreground">{t(r.cost_may_be_low ? "usage.costMayBeLow" : "usage.costEstimated")}</span>
    </span>
  );
}

// RecentRequests pages through the usage log, newest first.
function RecentRequests({ member, application }: { member?: string; application?: string }) {
  const { t } = useTranslation();
  const reason = useReason();
  const [session, setSession] = useState("");
  const log = useInfiniteQuery({
    queryKey: qk.usageRecent(session, member ?? "", application ?? ""),
    queryFn: ({ pageParam }) => api.get<Page & { requests?: UsageRecord[] }>(recent, { session, member, application, limit: 50, after: pageParam }),
    initialPageParam: "",
    getNextPageParam: (page) => page.next || undefined,
  });
  const col = columns<UsageRecord>();
  const recordColumns = col.columns([
    col.display({ id: "time", header: t("common.time"), cell: ({ row }) => <When value={row.original.created_at} /> }),
    col.display({ id: "route", header: t("common.route"), meta: { className: "@max-3xl/table:hidden" }, cell: ({ row }) => <Clip max="max-w-36">{row.original.route ?? "—"}</Clip> }),
    col.display({
      id: "served",
      header: t("usage.servedBy"),
      cell: ({ row: { original: r } }) => (
        <span className="flex items-center gap-2.5 whitespace-nowrap">
          {r.upstream_model && <ModelMark model={r.upstream_model} provider={r.provider} size="xs" tile />}
          <span className="flex max-w-60 min-w-0 @max-3xl/table:max-w-32 flex-col leading-tight">
            <span className="truncate" title={r.upstream_model}>{r.upstream_model || "—"}</span>
            <span className="truncate text-xs text-muted-foreground">{[r.provider, r.credential].filter(Boolean).join(" · ")}</span>
          </span>
        </span>
      ),
    }),
    col.display({ id: "status", header: t("common.status"), cell: ({ row: { original: r } }) => (
        <span className="flex flex-col items-start gap-1">
          <Badge variant={r.status >= 400 || !r.status ? "destructive" : "success"}>{[r.status || "", r.error_kind && reason(r.error_kind)].filter(Boolean).join(" ")}</Badge>
          {!!r.safety?.length && <span className="text-xs text-muted-foreground" title={r.safety.map((f) => `${f.policy}: ${f.rule} (${t(`safety.stages.${f.stage}`)}) ${t(`safety.actions.${f.action}`)} × ${f.count}`).join("\n")}>{t("usage.findings", { count: r.safety.reduce((n, f) => n + f.count, 0) })}</span>}
        </span>
      ) }),
    col.display({
      id: "tokens",
      header: t("usage.tokensInOut"),
      cell: ({ row: { original: r } }) => (
        <span className="whitespace-nowrap">
          {count(r.input_tokens + r.cache_read_tokens + (r.image_input_tokens ?? 0))} / {count(r.output_tokens + (r.image_output_tokens ?? 0))}
          {!!r.output_images && <span className="block text-xs text-muted-foreground">{t("usage.imageCount", { count: r.output_images })}</span>}
        </span>
      ),
      meta: { align: "right" },
    }),
    col.display({ id: "ttft", header: t("usage.firstToken"), cell: ({ row }) => millis(row.original.ttft_ms), meta: { align: "right", className: "@max-[62rem]/table:hidden" } }),
    col.display({ id: "duration", header: t("usage.duration"), cell: ({ row }) => millis(row.original.duration_ms), meta: { align: "right", className: "@max-[52rem]/table:hidden" } }),
    col.display({ id: "cost", header: t("common.cost"), cell: ({ row: { original: r } }) => <Cost of={r} />, meta: { align: "right" } }),
  ]);
  return (
    <Section
      flush
      title={t("usage.recent")}
      action={
        <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto">
          <Input className="h-8 min-w-0 flex-1 sm:w-44 sm:flex-none" aria-label={t("usage.filterSession")} placeholder={t("usage.filterSession")} value={session} onChange={(e) => setSession(e.target.value)} />
          <Button variant="outline" size="sm" className="h-8" onClick={() => log.refetch()} disabled={log.isFetching}>
            <RefreshCw data-icon="inline-start" className={log.isFetching ? "animate-spin" : undefined} />
            {t("common.refresh")}
          </Button>
        </div>
      }
    >
      <DataTable
        error={log.error}
        key={session}
        columns={recordColumns}
        rowId={(r) => r.id}
        loading={log.isPending}
        pageSize={50}
        cursor={{ pages: log.data?.pages.map((p) => p.requests ?? []) ?? [], hasMore: log.hasNextPage, loading: log.isFetchingNextPage, load: log.fetchNextPage }}
        empty={t("usage.noRecent")}
      />
    </Section>
  );
}
