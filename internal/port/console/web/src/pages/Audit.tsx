import { type AuditEntry, type Member } from "../lib/api";
import { time } from "../lib/format";
import { useT } from "../lib/lang";
import { useSession } from "../lib/session";
import { listAll, useLoad, usePaged } from "../lib/use";
import { Badge, Button, Card, type Column, ErrorNote, Mono, PageHeader, Table } from "../ui/kit";

export function Audit() {
  const t = useT();
  const { config } = useSession();
  const list = usePaged<AuditEntry>("/weir/v1/admin/audit", "entries", {});
  const members = useLoad(() => (config.mode === "team" ? listAll<Member>("/weir/v1/admin/members", "members") : Promise.resolve([] as Member[])), []);
  const who = (e: AuditEntry) => members.data?.find((m) => m.id === e.actor_member_id)?.name ?? e.actor_key_id ?? "weir";
  const columns: Column<AuditEntry>[] = [
    { head: t("Time", "时间"), cell: (e) => <span className="whitespace-nowrap">{time(e.created_at)}</span> },
    { head: t("Who", "操作者"), cell: who },
    { head: t("Action", "操作"), cell: (e) => <Badge tone={e.action === "delete" ? "danger" : e.action === "create" ? "success" : "neutral"}>{e.action}</Badge> },
    { head: t("Resource", "资源"), cell: (e) => <span>{e.resource} <Mono>{e.resource_id ?? ""}</Mono></span> },
    {
      head: t("Detail", "详情"),
      className: "max-w-md",
      cell: (e) => (e.detail ? <code className="line-clamp-2 font-mono text-[12px] break-all text-muted" title={JSON.stringify(e.detail, null, 2)}>{JSON.stringify(e.detail)}</code> : null),
    },
  ];
  return (
    <>
      <PageHeader title={t("Audit log", "审计日志")} description={t("Every change made through the admin API, newest first. Secrets never appear here.", "通过管理 API 做的每一次变更，按时间倒序。密钥不会出现在这里。")} />
      <ErrorNote error={list.error} />
      <Card>
        <Table rows={list.items} columns={columns} rowKey={(e) => e.id} empty={t("No changes yet.", "还没有变更。")} />
        {list.more && (
          <div className="border-t border-line p-3 text-center">
            <Button small disabled={list.loading} onClick={list.more}>
              {t("Load more", "加载更多")}
            </Button>
          </div>
        )}
      </Card>
    </>
  );
}
