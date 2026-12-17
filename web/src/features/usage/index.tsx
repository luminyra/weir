import { useInfiniteQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { RefreshCw } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { PageHeader } from "@/components/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { When } from "@/components/when";
import { groupings, UsageView } from "@/features/usage/usage-view";
import { api, type Page, type UsageRecord } from "@/lib/api";
import { count, millis, money } from "@/lib/format";
import { useReason } from "@/lib/reasons";

const route = getRouteApi("/admin/usage");

export function Usage() {
  const { t } = useTranslation();
  const filter = route.useSearch();
  const navigate = route.useNavigate();
  return (
    <>
      <PageHeader title={t("nav.pages.usage")} description={t("usage.description")} />
      <UsageView path="/weir/v1/admin/usage" groups={groupings} filter={filter} onFilter={(search) => navigate({ search, replace: true })} />
      <RecentRequests />
    </>
  );
}

// RecentRequests pages through the usage log, newest first.
function RecentRequests() {
  const { t } = useTranslation();
  const reason = useReason();
  const [session, setSession] = useState("");
  const log = useInfiniteQuery({
    queryKey: ["usage-recent", session],
    queryFn: ({ pageParam }) => api.get<Page & { requests?: UsageRecord[] }>("/weir/v1/admin/usage/recent", { session, limit: 50, after: pageParam }),
    initialPageParam: "",
    getNextPageParam: (page) => page.next || undefined,
  });
  const col = columns<UsageRecord>();
  const recordColumns = col.columns([
    col.display({ id: "time", header: t("common.time"), cell: ({ row }) => <When value={row.original.created_at} /> }),
    col.display({ id: "route", header: t("common.route"), cell: ({ row }) => <code className="font-mono text-[13px] whitespace-nowrap">{row.original.route ?? "—"}</code> }),
    col.display({
      id: "served",
      header: t("usage.servedBy"),
      cell: ({ row: { original: r } }) => (
        <span className="flex flex-col leading-tight whitespace-nowrap">
          <code className="font-mono text-[13px]">{r.upstream_model || "—"}</code>
          <span className="text-xs text-muted-foreground">{[r.provider, r.credential].filter(Boolean).join(" · ")}</span>
        </span>
      ),
    }),
    col.display({ id: "status", header: t("common.status"), cell: ({ row: { original: r } }) => <Badge variant={r.status >= 400 ? "destructive" : "success"}>{r.error_kind ? `${r.status} ${reason(r.error_kind)}` : r.status}</Badge> }),
    col.display({
      id: "tokens",
      header: t("usage.tokensInOut"),
      cell: ({ row: { original: r } }) => (
        <span className="whitespace-nowrap">
          {count(r.input_tokens + r.cache_read_tokens)} / {count(r.output_tokens)}
        </span>
      ),
      meta: { align: "right" },
    }),
    col.display({ id: "ttft", header: t("usage.firstToken"), cell: ({ row }) => millis(row.original.ttft_ms), meta: { align: "right" } }),
    col.display({ id: "duration", header: t("usage.duration"), cell: ({ row }) => millis(row.original.duration_ms), meta: { align: "right" } }),
    col.display({ id: "cost", header: t("common.cost"), cell: ({ row: { original: r } }) => (r.unpriced ? <Badge variant="warning">{t("common.unpriced")}</Badge> : money(r.cost)), meta: { align: "right" } }),
  ]);
  return (
    <Card className="mt-6 gap-0 pb-0">
      <CardHeader className="border-b">
        <CardTitle>{t("usage.recent")}</CardTitle>
        <CardAction className="flex items-center gap-2">
          <Input className="h-8 w-44" aria-label={t("usage.filterSession")} placeholder={t("usage.filterSession")} value={session} onChange={(e) => setSession(e.target.value)} />
          <Button variant="outline" size="sm" onClick={() => log.refetch()} disabled={log.isFetching}>
            <RefreshCw />
            {t("common.refresh")}
          </Button>
        </CardAction>
      </CardHeader>
      <ErrorAlert error={log.error} className="m-4 w-auto" />
      <DataTable
        key={session}
        columns={recordColumns}
        rowId={(r) => r.id}
        loading={log.isPending}
        pageSize={50}
        cursor={{ pages: log.data?.pages.map((p) => p.requests ?? []) ?? [], hasMore: log.hasNextPage, loading: log.isFetchingNextPage, load: log.fetchNextPage }}
        empty={t("usage.noRecent")}
      />
    </Card>
  );
}
