import { Ban, Plus } from "lucide-react";
import { useState } from "react";

import { api, type Budget, enc, type Key } from "../lib/api";
import { money, relative } from "../lib/format";
import { useT } from "../lib/lang";
import { useSession } from "../lib/session";
import { useLoad } from "../lib/use";
import { Button, Card, type Column, Confirm, ErrorNote, Field, FormModal, Input, Meter, Mono, PageHeader, SecretOnce, Table } from "../ui/kit";
import { windows } from "./Budgets";
import { keyState } from "./Keys";
import { groupings, UsageView } from "./Usage";

// SelfService is what any key sees: its member's keys, usage and budgets.
export function SelfService() {
  const t = useT();
  const { me } = useSession();
  const keys = useLoad(() => api.get<{ keys: Key[] }>("/weir/v1/me/keys").then((r) => r.keys), []);
  const budgets = useLoad(() => api.get<{ budgets: Budget[] }>("/weir/v1/me/budgets").then((r) => r.budgets), []);
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [secret, setSecret] = useState<string | null>(null);
  // The budgets name their subjects by ID; the signed-in key knows the
  // names of its own member, key and application.
  const subject = (b: Budget) => {
    const [kind, id] = b.subject.split(":");
    if (b.name) return b.name;
    if (kind === "member" && id === me?.member.id) return me.member.name;
    if (kind === "key" && id === me?.key?.id) return `${t("key", "密钥")} ${me.key.name || id}`;
    if (kind === "application" && id === me?.application?.id) return `${t("application", "应用")} ${me.application.name}`;
    return `${kind} ${id.slice(0, 8)}`;
  };
  const windowName = (w: string) => windows(t).find(([k]) => k === w)?.[1] ?? w;
  const columns: Column<Key>[] = [
    { head: t("Name", "名称"), cell: (k) => <span className="text-label-14">{k.name || "—"}</span> },
    { head: "ID", cell: (k) => <Mono>{k.id}</Mono> },
    { head: t("Last used", "最近使用"), cell: (k) => <span className="text-muted">{k.last_used_at ? relative(k.last_used_at) : t("never", "从未")}</span> },
    { head: t("State", "状态"), cell: (k) => keyState(k, t) },
    {
      head: "",
      align: "right",
      cell: (k) =>
        k.revoked_at || k.id === me?.key?.id ? null : (
          <Confirm
            label={t("Revoke", "吊销")}
            text={t(`Revoke key ${k.name || k.id}?`, `吊销密钥 ${k.name || k.id}？`)}
            onConfirm={async () => {
              await api.del(`/weir/v1/me/keys/${enc(k.id)}`);
              keys.reload();
            }}
          >
            {(o) => (
              <Button small tone="danger" onClick={o} icon={Ban}>
                {t("Revoke", "吊销")}
              </Button>
            )}
          </Confirm>
        ),
    },
  ];
  return (
    <>
      <PageHeader title={t("My account", "我的账户")} description={me ? `${me.member.name}${me.application ? ` · ${me.application.name}` : ""}` : undefined} />
      {(budgets.data?.length ?? 0) > 0 && (
        <Card title={t("My budgets", "我的预算")} className="mb-4">
          <div className="flex flex-col gap-4 px-4 py-3">
            {budgets.data!.flatMap((b) =>
              b.limits.map((l) => (
                <Meter key={b.subject + l.window} used={Number(l.spent ?? 0) + Number(l.reserved ?? 0)} limit={Number(l.max)} label={<><span>{subject(b)} · {windowName(l.window)}</span><span>{money(l.spent)} / {money(l.max)}</span></>} />
              )),
            )}
          </div>
        </Card>
      )}
      <Card
        title={t("My keys", "我的密钥")}
        actions={
          <Button small tone="primary" onClick={() => setCreating(true)} icon={Plus}>
            {t("Create key", "创建密钥")}
          </Button>
        }
      >
        <ErrorNote error={keys.error} />
        <Table rows={keys.data ?? []} loading={keys.loading} columns={columns} rowKey={(k) => k.id} />
      </Card>
      <div className="h-6" />
      <UsageView path="/weir/v1/me/usage" groups={groupings(t).filter(([k]) => !["member", "project", "provider", "credential", "application"].includes(k))} />
      <FormModal
        title={t("Create key", "创建密钥")}
        open={creating}
        onClose={() => setCreating(false)}
        submit={t("Create", "创建")}
        onSubmit={async () => {
          const r = await api.post<{ key: string }>("/weir/v1/me/keys", { name });
          setName("");
          setSecret(r.key);
          keys.reload();
        }}
      >
        <Field label={t("Name", "名称")}>
          <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="laptop" />
        </Field>
      </FormModal>
      <SecretOnce value={secret} onClose={() => setSecret(null)} />
    </>
  );
}
