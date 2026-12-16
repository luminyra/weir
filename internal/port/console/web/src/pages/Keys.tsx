import { useState } from "react";

import { type Application, api, enc, type Key, type Member, type Project } from "../lib/api";
import { relative } from "../lib/format";
import { useT } from "../lib/lang";
import { useSession } from "../lib/session";
import { listAll, useLoad } from "../lib/use";
import { Badge, Button, Card, Check, type Column, Confirm, ErrorNote, Field, FormModal, Input, Mono, PageHeader, SecretOnce, Select, Table } from "../ui/kit";

export function keyState(k: Key, t: (en: string, zh: string) => string) {
  if (k.revoked_at) return <Badge tone="danger">{t("revoked", "已吊销")}</Badge>;
  if (k.expires_at && new Date(k.expires_at) < new Date()) return <Badge tone="danger">{t("expired", "已过期")}</Badge>;
  if (k.expires_at) return <Badge tone="warning">{t(`expires ${relative(k.expires_at)}`, `${relative(k.expires_at)}过期`)}</Badge>;
  return <Badge tone="success">{t("active", "有效")}</Badge>;
}

export function Keys() {
  const t = useT();
  const { config, me } = useSession();
  const personal = config.mode === "personal";
  const [member, setMember] = useState(() => sessionStorage.getItem("weir.keys.member") ?? "");
  const members = useLoad(() => (personal ? Promise.resolve([] as Member[]) : listAll<Member>("/weir/v1/admin/members", "members")), []);
  const apps = useLoad(() => listAll<Application>("/weir/v1/admin/apps", "apps"), []);
  const keys = useLoad(() => listAll<Key>("/weir/v1/admin/keys", "keys", member ? { member } : {}), [member]);
  const [creating, setCreating] = useState(false);
  const [secret, setSecret] = useState<string | null>(null);
  const memberName = (id: string) => members.data?.find((m) => m.id === id)?.name ?? id.slice(0, 8);
  const appName = (id: string) => apps.data?.find((a) => a.id === id)?.name ?? id.slice(0, 8);

  const columns: Column<Key>[] = [
    { head: t("Name", "名称"), cell: (k) => <span className="text-label-14">{k.name || "—"}</span> },
    { head: "ID", cell: (k) => <Mono>{k.id}</Mono> },
    ...(personal ? [] : [{ head: t("Member", "成员"), cell: (k: Key) => memberName(k.member_id) }]),
    { head: t("Application", "应用"), cell: (k) => appName(k.application_id) },
    {
      head: t("Scope", "范围"),
      cell: (k) => (
        <span className="flex flex-wrap gap-1">
          {k.admin && <Badge tone="accent">admin</Badge>}
          {k.allowed?.length ? <span className="text-muted">{k.allowed.join(", ")}</span> : <span className="text-muted">{t("all models", "全部模型")}</span>}
          {k.rpm ? <Badge>{k.rpm} rpm</Badge> : null}
          {k.tpm ? <Badge>{k.tpm} tpm</Badge> : null}
        </span>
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
              <Button small tone="danger" onClick={open}>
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
            {!personal && (
              <div className="w-44">
              <Select
                aria-label={t("Member", "成员")}
                value={member}
                onChange={(e) => {
                  setMember(e.target.value);
                  sessionStorage.setItem("weir.keys.member", e.target.value);
                }}
                options={[["", t("All members", "全部成员")], ...(members.data ?? []).map((m): [string, string] => [m.id, m.name])]}
              />
              </div>
            )}
            <Button tone="primary" onClick={() => setCreating(true)}>
              {t("Create key", "创建密钥")}
            </Button>
          </>
        }
      />
      <ErrorNote error={keys.error} />
      <Card>
        <Table rows={keys.data ?? []} columns={columns} rowKey={(k) => k.id} empty={t("No keys.", "没有密钥。")} />
      </Card>
      <CreateKey open={creating} personal={personal} members={members.data ?? []} apps={apps.data ?? []} defaultMember={member} onClose={() => setCreating(false)} onCreated={(raw) => {
        setSecret(raw);
        keys.reload();
      }} />
      <SecretOnce value={secret} onClose={() => setSecret(null)} />
    </>
  );
}

function CreateKey({ open, personal, members, apps, defaultMember, onClose, onCreated }: { open: boolean; personal: boolean; members: Member[]; apps: Application[]; defaultMember: string; onClose: () => void; onCreated: (raw: string) => void }) {
  const t = useT();
  const projects = useLoad(() => (open && !personal ? listAll<Project>("/weir/v1/admin/projects", "projects") : Promise.resolve([] as Project[])), [open]);
  const [form, setForm] = useState({ name: "", member: "", application: "", project: "", allowed: "", rpm: "", tpm: "", expires: "", admin: false });
  const [lastOpen, setLastOpen] = useState(false);
  if (open !== lastOpen) {
    setLastOpen(open);
    if (open) setForm({ name: "", member: defaultMember, application: "", project: "", allowed: "", rpm: "", tpm: "", expires: "", admin: false });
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
        {!personal && (
          <Field label={t("Member", "成员")}>
            <Select value={form.member} required onChange={(e) => set({ member: e.target.value })} options={[["", "—"], ...members.map((m): [string, string] => [m.id, m.name])]} />
          </Field>
        )}
        <Field label={t("Application", "应用")}>
          <Select value={form.application} onChange={(e) => set({ application: e.target.value })} options={[["", t("default", "默认")], ...apps.map((a): [string, string] => [a.id, a.name])]} />
        </Field>
        {!personal && (
          <Field label={t("Project", "项目")}>
            <Select value={form.project} onChange={(e) => set({ project: e.target.value })} options={[["", t("none", "无")], ...(projects.data ?? []).map((p): [string, string] => [p.id, p.name])]} />
          </Field>
        )}
        <Field label={t("Expires", "过期时间")}>
          <Input type="date" value={form.expires} onChange={(e) => set({ expires: e.target.value })} />
        </Field>
      </div>
      <Field label={t("Allowed models", "允许的模型")} hint={t("Comma-separated route names; empty allows what the application allows.", "逗号分隔的路由名；留空则沿用应用的授权。")}>
        <Input value={form.allowed} onChange={(e) => set({ allowed: e.target.value })} placeholder="sonnet, gpt-*" />
      </Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t("Requests per minute", "每分钟请求数")}>
          <Input type="number" min={0} value={form.rpm} onChange={(e) => set({ rpm: e.target.value })} />
        </Field>
        <Field label={t("Tokens per minute", "每分钟 token 数")}>
          <Input type="number" min={0} value={form.tpm} onChange={(e) => set({ tpm: e.target.value })} />
        </Field>
      </div>
      {!personal && <Check label={t("Admin key — may use the admin API and this console", "管理员密钥：可使用管理 API 和本控制台")} checked={form.admin} onChange={(e) => set({ admin: e.target.checked })} />}
    </FormModal>
  );
}

