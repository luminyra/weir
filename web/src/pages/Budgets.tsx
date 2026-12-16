import { Gauge, Pencil, Plus, ShieldCheck, Trash2, Wallet, X } from "lucide-react";
import { useState } from "react";

import { type Application, api, type Budget, enc, type Key, type Limit, type Member, type Project } from "../lib/api";
import { money, percent } from "../lib/format";
import { type T, useT } from "../lib/lang";
import { listAll, useLoad } from "../lib/use";
import { Badge, Button, Card, type Column, Combo, Confirm, ErrorNote, Field, FormModal, IconButton, Input, Meter, PageHeader, Select, Stat, Table } from "../ui/kit";

export function windows(t: T): [string, string][] {
  return [
    ["day", t("day", "每天")],
    ["week", t("week", "每周")],
    ["month", t("month", "每月")],
    ["5h", t("rolling 5h", "滚动 5 小时")],
    ["24h", t("rolling 24h", "滚动 24 小时")],
  ];
}

function subjectKind(subject: string): string {
  return subject.split(":")[0];
}

export function Budgets() {
  const t = useT();
  const list = useLoad(() => listAll<Budget>("/weir/v1/admin/budgets", "budgets"), []);
  const [editing, setEditing] = useState<Budget | "new" | null>(null);
  const kinds: Record<string, string> = { member: t("member", "成员"), key: t("key", "密钥"), application: t("application", "应用"), project: t("project", "项目") };
  const columns: Column<Budget>[] = [
    {
      head: t("Who", "对象"),
      cell: (b) => (
        <span className="flex items-center gap-2">
          <Badge>{kinds[subjectKind(b.subject)] ?? subjectKind(b.subject)}</Badge>
          <span className="text-label-14">{b.name ?? b.subject.split(":")[1]}</span>
        </span>
      ),
    },
    {
      head: t("Limits", "限额"),
      cell: (b) => (
        <div className="flex flex-col gap-2 py-1">
          {b.limits.map((l) => {
            const used = Number(l.spent ?? 0) + Number(l.reserved ?? 0);
            return (
              <Meter
                key={l.window}
                used={used}
                limit={Number(l.max)}
                label={
                  <>
                    <span>{windows(t).find(([w]) => w === l.window)?.[1] ?? l.window}</span>
                    <span>
                      {money(l.spent)} {Number(l.reserved) > 0 ? `(+${money(l.reserved)} ${t("reserved", "预留")})` : ""} / {money(l.max)}
                    </span>
                  </>
                }
              />
            );
          })}
        </div>
      ),
    },
    {
      head: "",
      align: "right",
      cell: (b) => (
        <div className="flex justify-end gap-1.5">
          <Button small onClick={() => setEditing(b)} icon={Pencil}>
            {t("Edit", "编辑")}
          </Button>
          <Confirm
            text={t("Remove these limits?", "移除这些限额？")}
            onConfirm={async () => {
              await api.del(`/weir/v1/admin/budgets/${enc(b.subject)}`);
              list.reload();
            }}
          >
            {(o) => (
              <Button small tone="danger" onClick={o} icon={Trash2}>
                {t("Remove", "移除")}
              </Button>
            )}
          </Confirm>
        </div>
      ),
    },
  ];
  const limits = (list.data ?? []).flatMap((b) =>
    b.limits.map((l) => ({ name: b.name ?? b.subject.split(":")[1], window: l.window, used: Number(l.spent ?? 0) + Number(l.reserved ?? 0), max: Number(l.max) })),
  );
  const near = limits.filter((l) => l.max > 0 && l.used / l.max >= 0.8).length;
  const fullest = limits.filter((l) => l.max > 0).sort((a, b) => b.used / b.max - a.used / a.max)[0];
  return (
    <>
      <PageHeader
        title={t("Budgets", "预算")}
        description={t("Spending limits per member, key, application or project. weir reserves a request's cost before sending it and settles the real cost after.", "按成员、密钥、应用或项目设置花费上限。weir 在发出请求前预留费用，结束后按实际费用结算。")}
        actions={
          <Button tone="primary" onClick={() => setEditing("new")} icon={Plus}>
            {t("Set a budget", "设置预算")}
          </Button>
        }
      />
      <ErrorNote error={list.error} />
      {(list.data?.length ?? 0) > 0 && (
        <div className="mb-4 grid grid-cols-2 gap-3 lg:grid-cols-3">
          <Stat icon={ShieldCheck} label={t("Budgets", "预算")} value={list.data?.length ?? 0} sub={t(`${limits.length} limits`, `共 ${limits.length} 条限额`)} />
          <Stat icon={Gauge} label={t("Near their limit", "接近上限")} value={near} sub={t("at 80% or more", "已用 80% 及以上")} />
          <Stat icon={Wallet} label={t("Fullest", "使用率最高")} value={fullest ? percent(fullest.used, fullest.max) : "—"} sub={fullest ? `${fullest.name} · ${windows(t).find(([w]) => w === fullest.window)?.[1] ?? fullest.window}` : undefined} />
        </div>
      )}
      <Card>
        <Table rows={list.data ?? []} loading={list.loading} columns={columns} rowKey={(b) => b.subject} empty={t("No budgets: spending is unlimited.", "没有预算：花费不受限制。")} />
      </Card>
      <BudgetEditor budget={editing} onClose={() => setEditing(null)} onSaved={list.reload} />
    </>
  );
}

function BudgetEditor({ budget, onClose, onSaved }: { budget: Budget | "new" | null; onClose: () => void; onSaved: () => void }) {
  const t = useT();
  const isNew = budget === "new";
  const [kind, setKind] = useState("member");
  const [who, setWho] = useState("");
  const [limits, setLimits] = useState<Limit[]>([]);
  const [last, setLast] = useState<typeof budget>(null);
  if (budget !== last) {
    setLast(budget);
    if (budget) {
      setKind(isNew ? "member" : subjectKind(budget.subject));
      setWho("");
      setLimits(isNew ? [{ window: "month", max: "" }] : budget.limits.map((l) => ({ window: l.window, max: l.max })));
    }
  }
  const options = useLoad(async (): Promise<[string, string][]> => {
    if (!isNew) return [];
    switch (kind) {
      case "member":
        return (await listAll<Member>("/weir/v1/admin/members", "members")).map((m) => [m.id, m.name]);
      case "key":
        return (await listAll<Key>("/weir/v1/admin/keys", "keys")).filter((k) => !k.revoked_at).map((k) => [k.id, `${k.name || k.id} (${k.id})`]);
      case "application":
        return (await listAll<Application>("/weir/v1/admin/apps", "apps")).map((a) => [a.id, a.name]);
      default:
        return (await listAll<Project>("/weir/v1/admin/projects", "projects")).map((p) => [p.id, p.name]);
    }
  }, [kind, isNew]);
  const setLimit = (i: number, patch: Partial<Limit>) => setLimits(limits.map((l, j) => (j === i ? { ...l, ...patch } : l)));
  return (
    <FormModal
      title={isNew ? t("Set a budget", "设置预算") : t(`Budget of ${(budget as Budget | null)?.name ?? ""}`, `${(budget as Budget | null)?.name ?? ""} 的预算`)}
      open={budget !== null}
      onClose={onClose}
      onSubmit={async () => {
        const subject = isNew ? `${kind}:${who}` : (budget as Budget).subject;
        await api.put(`/weir/v1/admin/budgets/${enc(subject)}`, { limits: limits.filter((l) => l.max !== "") });
        onSaved();
      }}
    >
      {isNew && (
        <div className="grid gap-4 sm:grid-cols-[9rem_1fr]">
          <Field label={t("For a", "对象类型")}>
            <Select
              value={kind}
              onValueChange={(v) => {
                setKind(v);
                setWho("");
              }}
              options={[
                ["member", t("member", "成员")],
                ["key", t("key", "密钥")],
                ["application", t("application", "应用")],
                ["project", t("project", "项目")],
              ]}
            />
          </Field>
          <Field label={t("Which", "具体对象")}>
            <Combo value={who} required onValueChange={(v) => setWho(v)} options={[["", t("Choose…", "请选择…")], ...(options.data ?? [])]} />
          </Field>
        </div>
      )}
      <div className="flex flex-col gap-2">
        <span className="text-label-12 text-muted">{t("Limits in USD", "限额（美元）")}</span>
        {limits.map((l, i) => (
          <div key={i} className="grid grid-cols-[1fr_1fr_auto] gap-2">
            <Select aria-label={t("Window", "周期")} value={windows(t).some(([w]) => w === l.window) ? l.window : "custom"} onValueChange={(v) => setLimit(i, { window: v === "custom" ? "12h" : v })} options={[...windows(t), ["custom", t("other duration…", "其他时长…")]]} />
            {windows(t).some(([w]) => w === l.window) ? (
              <Input aria-label={t("Maximum", "上限")} inputMode="decimal" placeholder="100" value={l.max} onChange={(e) => setLimit(i, { max: e.target.value })} />
            ) : (
              <div className="grid grid-cols-2 gap-2">
                <Input aria-label={t("Duration", "时长")} value={l.window} onChange={(e) => setLimit(i, { window: e.target.value })} />
                <Input aria-label={t("Maximum", "上限")} inputMode="decimal" placeholder="100" value={l.max} onChange={(e) => setLimit(i, { max: e.target.value })} />
              </div>
            )}
            <IconButton icon={X} small label={t("Remove limit", "移除限额")} onClick={() => setLimits(limits.filter((_, j) => j !== i))} />
          </div>
        ))}
        <div>
          <Button small onClick={() => setLimits([...limits, { window: "day", max: "" }])} icon={Plus}>
            {t("Add limit", "添加限额")}
          </Button>
        </div>
      </div>
    </FormModal>
  );
}
