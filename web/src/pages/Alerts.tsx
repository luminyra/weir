import { Pencil, Plus, Trash2 } from "lucide-react";
import { useState } from "react";

import { type Alert, api, enc } from "../lib/api";
import { useT } from "../lib/lang";
import { listAll, useLoad } from "../lib/use";
import { Badge, Button, Card, Check, type Column, Confirm, ErrorNote, Field, FormModal, Input, Mono, PageHeader, Select, Switch, Table } from "../ui/kit";

const events = [
  "budget.threshold",
  "credential.disabled",
  "credential.recovered",
  "provider.disabled",
  "provider.recovered",
  "provider.quota_low",
  "provider.balance_low",
  "key.expiring",
  "catalog.changed",
];

const formats = ["standard", "feishu", "wecom", "dingtalk", "slack"];

export function Alerts() {
  const t = useT();
  const list = useLoad(() => listAll<Alert>("/weir/v1/admin/alerts", "endpoints"), []);
  const [editing, setEditing] = useState<Alert | "new" | null>(null);
  const [tested, setTested] = useState<Record<string, string>>({});
  const columns: Column<Alert>[] = [
    { head: t("Name", "名称"), cell: (a) => <span className="text-label-14">{a.name}</span> },
    { head: t("Format", "格式"), cell: (a) => <Badge>{a.format}</Badge> },
    { head: "URL", cell: (a) => <Mono>{a.url.replace(/(\?|#).*/, "…")}</Mono> },
    { head: t("Events", "事件"), cell: (a) => <span className="text-muted">{a.events?.length ? a.events.join(", ") : t("all", "全部")}</span> },
    { head: t("State", "状态"), cell: (a) => (a.disabled ? <Badge tone="danger">{t("off", "停用")}</Badge> : <Badge tone="success">{t("on", "启用")}</Badge>) },
    {
      head: "",
      align: "right",
      cell: (a) => (
        <div className="flex items-center justify-end gap-1.5">
          {tested[a.id] && <span className="text-label-12 text-muted">{tested[a.id]}</span>}
          <Button
            small
            onClick={async () => {
              try {
                const r = await api.post<{ ok: boolean; error?: string }>(`/weir/v1/admin/alerts/${enc(a.id)}/test`);
                setTested({ ...tested, [a.id]: r.ok ? t("delivered", "已送达") : (r.error ?? t("failed", "失败")) });
              } catch (e) {
                setTested({ ...tested, [a.id]: (e as Error).message });
              }
            }}
          >
            {t("Send test", "发送测试")}
          </Button>
          <Button small onClick={() => setEditing(a)} icon={Pencil}>
            {t("Edit", "编辑")}
          </Button>
          <Confirm
            text={t(`Delete alert endpoint ${a.name}?`, `删除告警端点 ${a.name}？`)}
            onConfirm={async () => {
              await api.del(`/weir/v1/admin/alerts/${enc(a.id)}`);
              list.reload();
            }}
          >
            {(o) => (
              <Button small tone="danger" onClick={o} icon={Trash2}>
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
        title={t("Alerts", "告警")}
        description={t("Webhooks weir calls when a provider or credential turns off, a budget or allowance runs low, or a key is about to expire.", "当供应商或凭据停用、预算或额度不足、密钥即将过期时，weir 调用的 Webhook。")}
        actions={
          <Button tone="primary" onClick={() => setEditing("new")} icon={Plus}>
            {t("Add endpoint", "添加端点")}
          </Button>
        }
      />
      <ErrorNote error={list.error} />
      <Card>
        <Table rows={list.data ?? []} loading={list.loading} columns={columns} rowKey={(a) => a.id} empty={t("No alert endpoints.", "没有告警端点。")} />
      </Card>
      <AlertEditor alert={editing} onClose={() => setEditing(null)} onSaved={list.reload} />
    </>
  );
}

function AlertEditor({ alert, onClose, onSaved }: { alert: Alert | "new" | null; onClose: () => void; onSaved: () => void }) {
  const t = useT();
  const isNew = alert === "new";
  const [form, setForm] = useState({ name: "", url: "", format: "standard", secret: "", events: [] as string[], disabled: false });
  const [last, setLast] = useState<typeof alert>(null);
  if (alert !== last) {
    setLast(alert);
    if (alert) setForm(isNew ? { name: "", url: "", format: "standard", secret: "", events: [], disabled: false } : { name: alert.name, url: alert.url, format: alert.format, secret: "", events: alert.events ?? [], disabled: !!alert.disabled });
  }
  const set = (patch: Partial<typeof form>) => setForm({ ...form, ...patch });
  return (
    <FormModal
      title={isNew ? t("Add alert endpoint", "添加告警端点") : t("Edit alert endpoint", "编辑告警端点")}
      open={alert !== null}
      onClose={onClose}
      onSubmit={async () => {
        const body: Record<string, unknown> = { name: form.name, url: form.url, format: form.format, events: form.events, disabled: form.disabled };
        if (form.secret) body.secret = form.secret;
        if (isNew) await api.post("/weir/v1/admin/alerts", body);
        else await api.patch(`/weir/v1/admin/alerts/${enc((alert as Alert).id)}`, body);
        onSaved();
      }}
    >
      <Field label={t("Name", "名称")}>
        <Input value={form.name} required onChange={(e) => set({ name: e.target.value })} placeholder="ops" />
      </Field>
      <Field label="URL">
        <Input value={form.url} required onChange={(e) => set({ url: e.target.value })} placeholder="https://open.feishu.cn/open-apis/bot/v2/hook/…" />
      </Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t("Format", "格式")}>
          <Select value={form.format} onValueChange={(v) => set({ format: v })} options={formats} />
        </Field>
        <Field label={t("Signing secret", "签名密钥")} hint={isNew ? undefined : t("Leave empty to keep the current one.", "留空则保持不变。")}>
          <Input type="password" autoComplete="off" value={form.secret} onChange={(e) => set({ secret: e.target.value })} />
        </Field>
      </div>
      <fieldset className="flex flex-col gap-2">
        <legend className="mb-1 text-label-12 text-muted">{t("Events (none checked means all)", "事件（都不勾选表示全部）")}</legend>
        <div className="grid gap-2 sm:grid-cols-2">
          {events.map((ev) => (
            <Check key={ev} label={ev} checked={form.events.includes(ev)} onCheckedChange={(checked) => set({ events: checked ? [...form.events, ev] : form.events.filter((x) => x !== ev) })} />
          ))}
        </div>
      </fieldset>
      <Switch label={t("Turned off", "停用")} checked={form.disabled} onCheckedChange={(checked) => set({ disabled: checked })} />
    </FormModal>
  );
}
