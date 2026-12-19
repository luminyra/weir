import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { PageHeader } from "@/components/page-header";
import { Clip, Hint, When } from "@/components/when";
import { Badge } from "@/components/ui/badge";
import { Card } from "@/components/ui/card";
import { api, type AuditEntry, type Page } from "@/lib/api";
import { membersQuery } from "@/lib/queries";

// Audit pages through every change made through the admin API, newest
// first.
export function Audit() {
  const { t } = useTranslation();
  const members = useQuery(membersQuery);
  const log = useInfiniteQuery({
    queryKey: ["audit"],
    queryFn: ({ pageParam }) => api.get<Page & { entries?: AuditEntry[] }>("/weir/v1/admin/audit", { limit: 50, after: pageParam }),
    initialPageParam: "",
    getNextPageParam: (page) => page.next || undefined,
  });
  const who = (e: AuditEntry) => members.data?.find((m) => m.id === e.actor_member_id)?.name ?? e.actor_key_id ?? "weir";
  const col = columns<AuditEntry>();
  const cols = col.columns([
    col.display({ id: "time", header: t("common.time"), cell: ({ row }) => <When value={row.original.created_at} /> }),
    col.display({ id: "who", header: t("budgets.who"), cell: ({ row }) => <Clip max="max-w-48">{who(row.original)}</Clip> }),
    col.display({ id: "action", header: t("audit.action"), cell: ({ row: { original: e } }) => <Badge variant={e.action === "delete" ? "destructive" : "outline"}>{e.action}</Badge> }),
    col.display({
      id: "resource",
      header: t("audit.resource"),
      cell: ({ row: { original: e } }) => (
        <span>
          {e.resource} <code className="font-mono text-xs text-muted-foreground">{e.resource_id ?? ""}</code>
        </span>
      ),
    }),
    col.display({
      id: "detail",
      header: t("audit.detail"),
      meta: { className: "max-w-md", wide: true },
      cell: ({ row: { original: e } }) =>
        e.detail ? (
          <Hint content={<pre className="font-mono text-xs">{JSON.stringify(e.detail, null, 2)}</pre>}>
            <code className="line-clamp-3 max-w-md font-mono max-sm:max-w-none text-xs [overflow-wrap:anywhere] whitespace-normal text-muted-foreground">{JSON.stringify(e.detail).replaceAll(",\"", ", \"")}</code>
          </Hint>
        ) : null,
    }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.audit")} description={t("audit.description")} />
      <ErrorAlert error={log.error} className="mb-4" />
      <Card className="py-0">
        <DataTable
          columns={cols}
          rowId={(e) => e.id}
          loading={log.isPending}
          empty={t("audit.empty")}
          pageSize={50}
          cursor={{ pages: log.data?.pages.map((p) => p.entries ?? []) ?? [], hasMore: log.hasNextPage, loading: log.isFetchingNextPage, load: log.fetchNextPage }}
        />
      </Card>
    </>
  );
}
