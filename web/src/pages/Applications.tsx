import { Pencil, Plus, Trash2 } from "lucide-react";
import { useState } from "react";

import { type Application, api, enc, type Project, type Provider } from "../lib/api";
import { time } from "../lib/format";
import { useT } from "../lib/lang";
import { listAll, useLoad } from "../lib/use";
import { Badge, Button, Card, Check, type Column, Confirm, ErrorNote, Field, FormModal, Input, NumberInput, PageHeader, Table } from "../ui/kit";

const defaultApp = "00000000-0000-4000-8000-000000000001";

export function Applications() {
  const t = useT();
  return (
    <>
      <PageHeader
        title={t("Applications & projects", "应用与项目")}
        description={t("Applications grant models to their keys. Projects group keys for usage and budgets.", "应用决定其密钥可以使用哪些模型；项目用于按组统计用量和设置预算。")}
      />
      <Apps />
      <div className="h-6" />
      <Projects />
    </>
  );
}

function Apps() {
  const t = useT();
  const list = useLoad(() => listAll<Application>("/weir/v1/admin/apps", "apps"), []);
  const providers = useLoad(() => listAll<Provider>("/weir/v1/admin/providers", "providers"), []);
  const [editing, setEditing] = useState<Application | "new" | null>(null);
  const [name, setName] = useState("");
  const [allowed, setAllowed] = useState("");
  const [allowedProviders, setAllowedProviders] = useState<string[]>(["*"]);
  const [concurrency, setConcurrency] = useState("");
  const open = (a: Application | "new") => {
    setEditing(a);
    setName(a === "new" ? "" : a.name);
    setAllowed(a === "new" ? "*" : a.allowed.join(", "));
    setAllowedProviders(a === "new" ? ["*"] : a.allowed_providers ?? ["*"]);
    setConcurrency(a === "new" ? "" : String(a.max_concurrency ?? 0));
  };
  const providerNames = new Map((providers.data ?? []).map((p) => [p.id, p.name]));
  const grantable = [...providerNames.entries()];
  for (const id of allowedProviders) {
    if (id !== "*" && !providerNames.has(id)) grantable.push([id, id]);
  }
  const columns: Column<Application>[] = [
    { head: t("Name", "名称"), cell: (a) => <span className="text-label-14">{a.name}</span> },
    { head: t("Models", "模型"), cell: (a) => <span className="text-muted">{a.allowed.length === 0 ? t("none", "无") : a.allowed.join(", ")}</span> },
    {
      head: t("Providers", "供应商"),
      cell: (a) => {
        const ids = a.allowed_providers ?? ["*"];
        return ids.includes("*") ? t("All", "全部") : ids.map((id) => providerNames.get(id) ?? id).join(", ") || t("None", "无");
      },
    },
    { head: t("Concurrency", "并发上限"), cell: (a) => a.max_concurrency || t("Unlimited", "不限") },
    { head: t("State", "状态"), cell: (a) => (a.disabled ? <Badge tone="danger">{t("disabled", "已禁用")}</Badge> : <Badge tone="success">{t("active", "正常")}</Badge>) },
    { head: t("Created", "创建于"), cell: (a) => <span className="text-muted">{time(a.created_at)}</span> },
    {
      head: "",
      align: "right",
      cell: (a) => (
        <div className="flex justify-end gap-1.5">
          <Button small onClick={() => open(a)} icon={Pencil}>
            {t("Edit", "编辑")}
          </Button>
          {a.id !== defaultApp && (
            <>
              <Button
                small
                onClick={async () => {
                  await api.patch(`/weir/v1/admin/apps/${enc(a.id)}`, { disabled: !a.disabled });
                  list.reload();
                }}
              >
                {a.disabled ? t("Enable", "启用") : t("Disable", "禁用")}
              </Button>
              <Confirm
                text={t(`Delete application ${a.name}? Its keys stop working.`, `删除应用 ${a.name}？它的密钥将失效。`)}
                onConfirm={async () => {
                  await api.del(`/weir/v1/admin/apps/${enc(a.id)}`);
                  list.reload();
                }}
              >
                {(o) => (
                  <Button small tone="danger" onClick={o} icon={Trash2}>
                    {t("Delete", "删除")}
                  </Button>
                )}
              </Confirm>
            </>
          )}
        </div>
      ),
    },
  ];
  return (
    <Card
      title={t("Applications", "应用")}
      actions={
        <Button small tone="primary" onClick={() => open("new")} icon={Plus}>
          {t("Add application", "添加应用")}
        </Button>
      }
    >
      <ErrorNote error={list.error} />
      <Table rows={list.data ?? []} loading={list.loading} columns={columns} rowKey={(a) => a.id} />
      <FormModal
        title={editing === "new" ? t("Add application", "添加应用") : t("Edit application", "编辑应用")}
        open={editing !== null}
        onClose={() => setEditing(null)}
        onSubmit={async () => {
          const body = { name, allowed: allowed.split(",").map((s) => s.trim()).filter(Boolean), max_concurrency: Number(concurrency), allowed_providers: allowedProviders };
          if (editing === "new") await api.post("/weir/v1/admin/apps", body);
          else if (editing) await api.patch(`/weir/v1/admin/apps/${enc(editing.id)}`, body);
          list.reload();
        }}
      >
        <Field label={t("Name", "名称")}>
          <Input value={name} required onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label={t("Allowed models", "允许的模型")} hint={t("Enter exact route names separated by commas, or * to allow all current and future routes.", "填写逗号分隔的完整路由名，或填 * 授权当前及之后新增的全部路由。")}>
          <Input value={allowed} onChange={(e) => setAllowed(e.target.value)} />
        </Field>
        <fieldset className="grid gap-2">
          <legend className="mb-2 text-label-14">{t("Providers", "供应商")}</legend>
          <Check label={t("Allow every provider, including ones added later", "允许所有供应商，包括之后新增的")} checked={allowedProviders.includes("*")} onCheckedChange={(checked) => setAllowedProviders(checked ? ["*"] : [])} />
          {!allowedProviders.includes("*") && (
            <>
              <p className="text-copy-12 text-muted">{t("Only the checked providers serve requests and take over after a failure.", "请求和故障切换都只会使用勾选的供应商。")}</p>
              <ErrorNote error={providers.error} />
              <div className="grid max-h-40 gap-2 overflow-auto">
                {grantable.map(([id, label]) => (
                  <Check key={id} label={label} checked={allowedProviders.includes(id)} onCheckedChange={(checked) => setAllowedProviders((current) => checked ? [...current, id] : current.filter((v) => v !== id))} />
                ))}
              </div>
            </>
          )}
        </fieldset>
        <Field label={t("Concurrency limit", "并发上限")} hint={t("Shared by every key in this application. Zero is unlimited.", "该应用的所有 Key 共享上限。填 0 为不限。")}>
          <NumberInput min={0} max={2147483647} value={concurrency} onValueChange={(n) => setConcurrency(n === null ? "" : String(n))} />
        </Field>
      </FormModal>
    </Card>
  );
}

function Projects() {
  const t = useT();
  const list = useLoad(() => listAll<Project>("/weir/v1/admin/projects", "projects"), []);
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const columns: Column<Project>[] = [
    { head: t("Name", "名称"), cell: (p) => <span className="text-label-14">{p.name}</span> },
    { head: t("Created", "创建于"), cell: (p) => <span className="text-muted">{time(p.created_at)}</span> },
    {
      head: "",
      align: "right",
      cell: (p) => (
        <Confirm
          text={t(`Delete project ${p.name}?`, `删除项目 ${p.name}？`)}
          onConfirm={async () => {
            await api.del(`/weir/v1/admin/projects/${enc(p.id)}`);
            list.reload();
          }}
        >
          {(o) => (
            <Button small tone="danger" onClick={o} icon={Trash2}>
              {t("Delete", "删除")}
            </Button>
          )}
        </Confirm>
      ),
    },
  ];
  return (
    <Card
      title={t("Projects", "项目")}
      actions={
        <Button small tone="primary" onClick={() => setCreating(true)} icon={Plus}>
          {t("Add project", "添加项目")}
        </Button>
      }
    >
      <ErrorNote error={list.error} />
      <Table rows={list.data ?? []} loading={list.loading} columns={columns} rowKey={(p) => p.id} empty={t("No projects.", "没有项目。")} />
      <FormModal
        title={t("Add project", "添加项目")}
        open={creating}
        onClose={() => setCreating(false)}
        submit={t("Add", "添加")}
        onSubmit={async () => {
          await api.post("/weir/v1/admin/projects", { name });
          setName("");
          list.reload();
        }}
      >
        <Field label={t("Name", "名称")}>
          <Input value={name} required onChange={(e) => setName(e.target.value)} />
        </Field>
      </FormModal>
    </Card>
  );
}
