import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { Section } from "@/components/section";
import { SelectDropdown } from "@/components/select-dropdown";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Clip, Hint, When } from "@/components/when";
import { api, type MCPCall, mcpOutcomes, type MCPServer, type Page } from "@/lib/api";
import { count, millis } from "@/lib/format";
import { appsQuery, membersQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";

// CallLog pages through the calls of tools, newest first.
export function CallLog({ servers }: { servers: MCPServer[] }) {
  const { t } = useTranslation();
  const apps = useQuery(appsQuery);
  const members = useQuery(membersQuery);
  const [server, setServer] = useState("");
  const [outcome, setOutcome] = useState("");
  const log = useInfiniteQuery({
    queryKey: qk.mcpCalls(server, outcome),
    queryFn: ({ pageParam }) => api.get<Page & { calls?: MCPCall[] }>("/weir/v1/admin/mcp-calls", { server, outcome, limit: 50, after: pageParam }),
    initialPageParam: "",
    getNextPageParam: (page) => page.next || undefined,
  });
  const col = columns<MCPCall>();
  const cols = col.columns([
    col.display({ id: "time", header: t("common.time"), cell: ({ row }) => <When value={row.original.created_at} /> }),
    col.display({
      id: "tool",
      header: t("mcp.tool"),
      cell: ({ row: { original: c } }) => (
        <span className="flex max-w-64 flex-col leading-tight">
          <span className="truncate font-mono text-[13px]" title={c.tool}>{c.tool}</span>
          <span className="truncate text-xs text-muted-foreground">{c.server || "—"}</span>
        </span>
      ),
    }),
    col.display({
      id: "caller",
      header: t("common.application"),
      meta: { className: "@max-[52rem]/table:hidden" },
      cell: ({ row: { original: c } }) => (
        <span className="flex max-w-44 flex-col leading-tight">
          <span className="truncate">{apps.data?.find((a) => a.id === c.application_id)?.name ?? c.application_id ?? "—"}</span>
          <span className="truncate text-xs text-muted-foreground">{members.data?.find((m) => m.id === c.member_id)?.name ?? c.member_id}</span>
        </span>
      ),
    }),
    col.display({
      id: "outcome",
      header: t("mcp.outcome"),
      cell: ({ row: { original: c } }) => (
        <span className="flex flex-col items-start gap-1">
          <Badge variant={c.outcome === "ok" ? "success" : c.outcome === "tool_error" || c.outcome === "canceled" ? "warning" : "destructive"}>{t(`mcp.outcomes.${c.outcome}`)}</Badge>
          {!!c.safety?.length && <span className="text-xs text-muted-foreground" title={c.safety.map((f) => `${f.policy}: ${f.rule} (${t(`safety.stages.${f.stage}`)}) ${t(`safety.actions.${f.action}`)} × ${f.count}`).join("\n")}>{t("usage.findings", { count: c.safety.reduce((n, f) => n + f.count, 0) })}</span>}
        </span>
      ),
    }),
    col.display({
      id: "arguments",
      header: t("mcp.arguments"),
      cell: ({ row: { original: c } }) => {
        if (!c.arguments) return "—";
        const text = JSON.stringify(c.arguments);
        return <Clip max="max-w-48" className="font-mono text-xs">{text}</Clip>;
      },
      meta: { className: "@max-[60rem]/table:hidden" },
    }),
    col.display({ id: "size", header: t("mcp.bytes"), cell: ({ row: { original: c } }) => <Hint content={t("mcp.bytesHint")}><span className="whitespace-nowrap">{count(c.request_bytes)} / {count(c.result_bytes)}</span></Hint>, meta: { align: "right", className: "@max-3xl/table:hidden" } }),
    col.display({ id: "duration", header: t("usage.duration"), cell: ({ row }) => millis(row.original.duration_ms), meta: { align: "right" } }),
  ]);
  return (
    <Section
      flush
      className="mt-6"
      title={t("mcp.calls")}
      action={
        <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto">
          <SelectDropdown size="sm" className="w-40" aria-label={t("mcp.server")} items={[{ value: "", label: t("mcp.allServers") }, ...servers.map((s) => ({ value: s.name, label: s.name }))]} value={server} onChange={setServer} />
          <SelectDropdown size="sm" className="w-44" aria-label={t("mcp.outcome")} items={[{ value: "", label: t("mcp.allOutcomes") }, ...mcpOutcomes.map((o) => ({ value: o, label: t(`mcp.outcomes.${o}`) }))]} value={outcome} onChange={setOutcome} />
          <Button variant="outline" size="sm" className="h-8" onClick={() => log.refetch()} disabled={log.isFetching}>
            <RefreshCw data-icon="inline-start" className={log.isFetching ? "animate-spin" : undefined} />
            {t("common.refresh")}
          </Button>
        </div>
      }
    >
      <ErrorAlert error={log.error} className="mx-6" />
      <DataTable
        key={`${server}-${outcome}`}
        columns={cols}
        rowId={(c) => c.id}
        loading={log.isPending}
        pageSize={50}
        cursor={{ pages: log.data?.pages.map((p) => p.calls ?? []) ?? [], hasMore: log.hasNextPage, loading: log.isFetchingNextPage, load: log.fetchNextPage }}
        empty={t("mcp.noCalls")}
      />
    </Section>
  );
}
