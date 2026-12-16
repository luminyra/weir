import { Ban, Plus } from "lucide-react";
import { useState } from "react";

import { type Application, api, enc, type Key, type Member, type Project } from "../lib/api";
import { relative } from "../lib/format";
import { useT } from "../lib/lang";
import { useSession } from "../lib/session";
import { listAll, useLoad } from "../lib/use";
import { Badge, Button, Card, Combo, type Column, Confirm, DateInput, ErrorNote, Field, FormModal, InlineNumber, Input, Mono, NumberInput, PageHeader, SecretOnce, Select, Switch, Table } from "../ui/kit";

export function keyState(k: Key, t: (en: string, zh: string) => string) {
  if (k.revoked_at) return <Badge tone="danger">{t("revoked", "已吊销")}</Badge>;
  if (k.expires_at && new Date(k.expires_at) < new Date()) return <Badge tone="danger">{t("expired", "已过期")}</Badge>;
  if (k.expires_at) return <Badge tone="warning">{t(`expires ${relative(k.expires_at)}`, `${relative(k.expires_at)}过期`)}</Badge>;
  return <Badge tone="success">{t("active", "有效")}</Badge>;
}

export function Keys() {
  const t = useT();
  const { me } = useSession();
  const [member, setMember] = useState(() => sessionStorage.getItem("weir.keys.member") ?? "");
  const members = useLoad(() => listAll<Member>("/weir/v1/admin/members", "members"), []);
  const apps = useLoad(() => listAll<Application>("/weir/v1/admin/apps", "apps"), []);
  const keys = useLoad(() => listAll<Key>("/weir/v1/admin/keys", "keys", member ? { member } : {}), [member]);
  const [creating, setCreating] = useState(false);
  const [secret, setSecret] = useState<string | null>(null);
  const memberName = (id: string) => members.data?.find((m) => m.id === id)?.name ?? id.slice(0, 8);
  const appName = (id: string) => apps.data?.find((a) => a.id === id)?.name ?? id.slice(0, 8);
  const scope = (k: Key) => {
    if (k.deny_all) return t("No models", "无模型权限");
    const grants = apps.data?.find((a) => a.id === k.application_id)?.allowed;
    if (grants?.length === 0) return t("No models", "无模型权限");
    if (k.allowed?.length) return k.allowed.join(", ");
    if (grants?.includes("*")) return t("All models", "全部模型");
    return grants?.join(", ") ?? t("Inherits application grants", "继承应用授权");
  };

  const columns: Column<Key>[] = [
    { head: t("Name", "名称"), cell: (k) => <span className="text-label-14">{k.name || "—"}</span> },
    { head: "ID", cell: (k) => <Mono>{k.id}</Mono> },
    { head: t("Member", "成员"), cell: (k) => memberName(k.member_id) },
    { head: t("Application", "应用"), cell: (k) => appName(k.application_id) },
    {
      head: t("Scope", "范围"),
      cell: (k) => (
        <span className="flex flex-wrap gap-1">
          {k.admin && <Badge tone="accent">admin</Badge>}
          <span className="text-muted">{scope(k)}</span>
          {k.rpm ? <Badge>{k.rpm} rpm</Badge> : null}
          {k.tpm ? <Badge>{k.tpm} tpm</Badge> : null}
        </span>
      ),
    },
    {
      head: t("Concurrency", "并发上限"),
      cell: (k) => (
        <InlineNumber label={t("Concurrency limit", "并发上限")} value={k.max_concurrency} save={async (max_concurrency) => {
          await api.patch(`/weir/v1/admin/keys/${enc(k.id)}`, { max_concurrency });
          keys.reload();
        }} />
      ),
    },
    { head: t("Last used", "最近使用"), cell: (k) => <span className="text-muted">{k.last_used_at ? relative(k.last_used_at) : t("never", "从未")}</span> },
    { head: t("State", "状态"), cell: (k) => keyState(k, t) },
    {
      head: "",
      align: "right",
      cell: (k) =>
        k.revoked_at || k.id === me?.key?.id ? null : (
          <Confirm
            label={t("Revoke", "吊销")}
            text={t(`Revoke key ${k.name || k.id}? Clients using it are refused at once.`, `吊销密钥 ${k.name || k.id}？使用它的客户端会立即被拒绝。`)}
            onConfirm={async () => {
              await api.patch(`/weir/v1/admin/keys/${enc(k.id)}`, { revoked: true });
              keys.reload();
            }}
          >
            {(open) => (
              <Button small tone="danger" icon={Ban} onClick={open}>
                {t("Revoke", "吊销")}
              </Button>
            )}
          </Confirm>
        ),
    },
  ];
  return (
    <>
      <PageHeader
        title={t("Keys", "密钥")}
        description={t("API keys for clients. Each belongs to a member and an application; weir stores only a hash.", "客户端使用的 API 密钥。每个密钥属于一个成员和一个应用，weir 只保存哈希。")}
        actions={
          <>
            <div className="w-48">
              <Combo
                aria-label={t("Member", "成员")}
                value={member}
                onValueChange={(v) => {
                  setMember(v);
                  sessionStorage.setItem("weir.keys.member", v);
                }}
                options={[["", t("All members", "全部成员")], ...(members.data ?? []).map((m): [string, string] => [m.id, m.name])]}
              />
            </div>
            <Button tone="primary" icon={Plus} onClick={() => setCreating(true)}>
              {t("Create key", "创建密钥")}
            </Button>
          </>
        }
      />
      <ErrorNote error={keys.error} />
      <Card>
        <Table rows={keys.data ?? []} loading={keys.loading} columns={columns} rowKey={(k) => k.id} empty={t("No keys.", "没有密钥。")} />
      </Card>
      <CreateKey open={creating} members={members.data ?? []} apps={apps.data ?? []} defaultMember={member} onClose={() => setCreating(false)} onCreated={(raw) => {
        setSecret(raw);
        keys.reload();
      }} />
      <SecretOnce value={secret} onClose={() => setSecret(null)} />
    </>
  );
}

function CreateKey({ open, members, apps, defaultMember, onClose, onCreated }: { open: boolean; members: Member[]; apps: Application[]; defaultMember: string; onClose: () => void; onCreated: (raw: string) => void }) {
  const t = useT();
  const projects = useLoad(() => (open ? listAll<Project>("/weir/v1/admin/projects", "projects") : Promise.resolve([] as Project[])), [open]);
  const [form, setForm] = useState({ name: "", member: "", application: "", project: "", allowed: "", rpm: "", tpm: "", concurrency: "", expires: "", admin: false });
  const [lastOpen, setLastOpen] = useState(false);
  if (open !== lastOpen) {
    setLastOpen(open);
    if (open) setForm({ name: "", member: defaultMember, application: "", project: "", allowed: "", rpm: "", tpm: "", concurrency: "", expires: "", admin: false });
  }
  const set = (patch: Partial<typeof form>) => setForm({ ...form, ...patch });
  return (
    <FormModal
      title={t("Create key", "创建密钥")}
      open={open}
      onClose={onClose}
      submit={t("Create", "创建")}
      onSubmit={async () => {
        const body: Record<string, unknown> = { name: form.name };
        if (form.member) body.member = form.member;
        if (form.application) body.application = form.application;
        if (form.project) body.project = form.project;
        if (form.allowed.trim()) body.allowed = form.allowed.split(",").map((s) => s.trim()).filter(Boolean);
        if (form.rpm) body.rpm = Number(form.rpm);
        if (form.tpm) body.tpm = Number(form.tpm);
        if (form.concurrency) body.max_concurrency = Number(form.concurrency);
        if (form.expires) body.expires_at = new Date(form.expires + "T23:59:59").toISOString();
        if (form.admin) body.admin = true;
        const r = await api.post<{ key: string }>("/weir/v1/admin/keys", body);
        onCreated(r.key);
      }}
    >
      <Field label={t("Name", "名称")}>
        <Input value={form.name} onChange={(e) => set({ name: e.target.value })} placeholder="laptop" />
      </Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t("Member", "成员")}>
          <Combo value={form.member} required onValueChange={(v) => set({ member: v })} options={[["", t("Choose a member", "选择成员")], ...members.map((m): [string, string] => [m.id, m.name])]} />
        </Field>
        <Field label={t("Application", "应用")}>
          <Select value={form.application} onValueChange={(v) => set({ application: v })} options={[["", t("default", "默认")], ...apps.map((a): [string, string] => [a.id, a.name])]} />
        </Field>
        <Field label={t("Project", "项目")}>
          <Select value={form.project} onValueChange={(v) => set({ project: v })} options={[["", t("none", "无")], ...(projects.data ?? []).map((p): [string, string] => [p.id, p.name])]} />
        </Field>
        <Field label={t("Expires", "过期时间")}>
          <DateInput value={form.expires} min={today()} clearable placeholder={t("Never", "永不过期")} onValueChange={(d) => set({ expires: d })} />
        </Field>
      </div>
      <Field label={t("Allowed models", "允许的模型")} hint={t("Comma-separated route names; empty allows what the application allows.", "逗号分隔的路由名；留空则沿用应用的授权。")}>
        <Input value={form.allowed} onChange={(e) => set({ allowed: e.target.value })} placeholder="sonnet, gpt-*" />
      </Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t("Requests per minute", "每分钟请求数")}>
          <NumberInput min={0} value={form.rpm} onValueChange={(n) => set({ rpm: n === null ? "" : String(n) })} />
        </Field>
        <Field label={t("Tokens per minute", "每分钟 token 数")}>
          <NumberInput min={0} value={form.tpm} onValueChange={(n) => set({ tpm: n === null ? "" : String(n) })} />
        </Field>
      </div>
      <Field label={t("Concurrency limit", "并发上限")} hint={t("Zero leaves this key subject to its application and member limits.", "填 0 时仍受应用和成员的并发上限约束。")}>
        <NumberInput min={0} max={2147483647} value={form.concurrency} onValueChange={(n) => set({ concurrency: n === null ? "" : String(n) })} />
      </Field>
      <Switch label={t("Admin key — may use the admin API and this console", "管理员密钥：可使用管理 API 和本控制台")} checked={form.admin} onCheckedChange={(checked) => set({ admin: checked })} />
    </FormModal>
  );
}

function today(): string {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}
