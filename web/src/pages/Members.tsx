import { Plus, Power, Trash2 } from "lucide-react";
import { useState } from "react";

import { api, enc, type Member } from "../lib/api";
import { time } from "../lib/format";
import { useT } from "../lib/lang";
import { useSession } from "../lib/session";
import { listAll, useLoad } from "../lib/use";
import { Badge, Button, Card, type Column, InlineNumber, Confirm, ErrorNote, Field, FormModal, Input, NumberInput, PageHeader, Select, Table } from "../ui/kit";

export function Members() {
  const t = useT();
  const { me } = useSession();
  const list = useLoad(() => listAll<Member>("/weir/v1/admin/members", "members"), []);
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [concurrency, setConcurrency] = useState("");
  const [role, setRole] = useState("member");
  const patch = async (m: Member, body: Partial<Member>) => {
    await api.patch(`/weir/v1/admin/members/${enc(m.id)}`, body);
    list.reload();
  };
  const columns: Column<Member>[] = [
    {
      head: t("Name", "名称"),
      cell: (m) => (
        <span className="flex items-center gap-2">
          <a className="text-label-14 text-accent-ink hover:underline" href="#/keys" onClick={() => sessionStorage.setItem("weir.keys.member", m.id)}>
            {m.name}
          </a>
          {m.id === me?.member.id && <Badge>{t("you", "你")}</Badge>}
        </span>
      ),
    },
    { head: t("Email", "邮箱"), cell: (m) => <span className="text-muted">{m.email ?? "—"}</span> },
    { head: t("Role", "角色"), cell: (m) => <Badge tone={m.role === "admin" ? "accent" : "neutral"}>{m.role === "admin" ? t("admin", "管理员") : t("member", "成员")}</Badge> },
    { head: t("State", "状态"), cell: (m) => (m.disabled ? <Badge tone="danger">{t("disabled", "已禁用")}</Badge> : <Badge tone="success">{t("active", "正常")}</Badge>) },
    {
      head: t("Concurrency", "并发上限"),
      cell: (m) => <InlineNumber label={t("Concurrency limit", "并发上限")} value={m.max_concurrency} save={(max_concurrency) => patch(m, { max_concurrency })} />,
    },
    { head: t("Created", "创建于"), cell: (m) => <span className="text-muted">{time(m.created_at)}</span> },
    {
      head: "",
      align: "right",
      cell: (m) =>
        m.id === me?.member.id ? null : (
          <div className="flex justify-end gap-1.5">
            <Button small onClick={() => patch(m, { role: m.role === "admin" ? "member" : "admin" })}>
              {m.role === "admin" ? t("Make member", "设为成员") : t("Make admin", "设为管理员")}
            </Button>
            <Button small onClick={() => patch(m, { disabled: !m.disabled })} icon={Power}>
              {m.disabled ? t("Enable", "启用") : t("Disable", "禁用")}
            </Button>
            <Confirm
              text={t(`Delete ${m.name}? Their keys stop working; their usage stays in the log.`, `删除 ${m.name}？其密钥将失效，用量记录会保留。`)}
              onConfirm={async () => {
                await api.del(`/weir/v1/admin/members/${enc(m.id)}`);
                list.reload();
              }}
            >
              {(open) => (
                <Button small tone="danger" onClick={open} icon={Trash2}>
                  {t("Delete", "删除")}
                </Button>
              )}
            </Confirm>
          </div>
        ),
    },
  ];
  return (
    <>
      <PageHeader
        title={t("Members", "成员")}
        description={t("The people who use the gateway. Usage, budgets and keys belong to members.", "使用网关的人。用量、预算和密钥都归属于成员。")}
        actions={
          <Button tone="primary" onClick={() => setCreating(true)} icon={Plus}>
            {t("Add member", "添加成员")}
          </Button>
        }
      />
      <ErrorNote error={list.error} />
      <Card>
        <Table rows={list.data ?? []} loading={list.loading} columns={columns} rowKey={(m) => m.id} />
      </Card>
      <FormModal
        title={t("Add member", "添加成员")}
        open={creating}
        onClose={() => setCreating(false)}
        submit={t("Add", "添加")}
        onSubmit={async () => {
          await api.post("/weir/v1/admin/members", { name, role, max_concurrency: Number(concurrency), ...(email ? { email } : {}) });
          setName("");
          setEmail("");
          setConcurrency("");
          list.reload();
        }}
      >
        <Field label={t("Name", "名称")}>
          <Input value={name} required onChange={(e) => setName(e.target.value)} placeholder="alice" />
        </Field>
        <Field label={t("Email", "邮箱")}>
          <Input type="email" value={email} onChange={(e) => setEmail(e.target.value)} />
        </Field>
        <Field label={t("Concurrency limit", "并发上限")} hint={t("Shared by all keys belonging to this member. Zero is unlimited.", "该成员的所有 Key 共享上限。填 0 为不限。")}>
          <NumberInput min={0} max={2147483647} value={concurrency} onValueChange={(n) => setConcurrency(n === null ? "" : String(n))} />
        </Field>
        <Field label={t("Role", "角色")}>
          <Select value={role} onValueChange={(v) => setRole(v)} options={[["member", t("member", "成员")], ["admin", t("admin — manages the gateway", "管理员：可管理网关")]]} />
        </Field>
      </FormModal>
    </>
  );
}
