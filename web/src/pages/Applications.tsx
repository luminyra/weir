import { useState } from "react";

import { type Application, api, enc, type Project } from "../lib/api";
import { time } from "../lib/format";
import { useT } from "../lib/lang";
import { useSession } from "../lib/session";
import { listAll, useLoad } from "../lib/use";
import { Badge, Button, Card, type Column, Confirm, ErrorNote, Field, FormModal, Input, PageHeader, Table } from "../ui/kit";

const defaultApp = "00000000-0000-4000-8000-000000000001";

export function Applications() {
  const t = useT();
  const { config } = useSession();
  return (
    <>
      <PageHeader
        title={config.mode === "personal" ? t("Applications", "应用") : t("Applications & projects", "应用与项目")}
        description={t("Applications grant models to their keys. Projects group keys for usage and budgets.", "应用决定其密钥可以使用哪些模型；项目用于按组统计用量和设置预算。")}
      />
      <Apps />
      {config.mode === "team" && (
        <>
          <div className="h-6" />
          <Projects />
        </>
      )}
    </>
  );
}

function Apps() {
  const t = useT();
  const list = useLoad(() => listAll<Application>("/weir/v1/admin/apps", "apps"), []);
  const [editing, setEditing] = useState<Application | "new" | null>(null);
  const [name, setName] = useState("");
  const [allowed, setAllowed] = useState("");
  const open = (a: Application | "new") => {
    setEditing(a);
    setName(a === "new" ? "" : a.name);
    setAllowed(a === "new" ? "*" : a.allowed.join(", "));
  };
  const columns: Column<Application>[] = [
    { head: t("Name", "名称"), cell: (a) => <span className="text-label-14">{a.name}</span> },
    { head: t("Models", "模型"), cell: (a) => <span className="text-muted">{a.allowed.length === 0 ? t("none", "无") : a.allowed.join(", ")}</span> },
    { head: t("State", "状态"), cell: (a) => (a.disabled ? <Badge tone="danger">{t("disabled", "已禁用")}</Badge> : <Badge tone="success">{t("active", "正常")}</Badge>) },
    { head: t("Created", "创建于"), cell: (a) => <span className="text-muted">{time(a.created_at)}</span> },
    {
      head: "",
      align: "right",
      cell: (a) => (
        <div className="flex justify-end gap-1.5">
          <Button small onClick={() => open(a)}>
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
                  <Button small tone="danger" onClick={o}>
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
        <Button small tone="primary" onClick={() => open("new")}>
          {t("Add application", "添加应用")}
        </Button>
      }
    >
      <ErrorNote error={list.error} />
      <Table rows={list.data ?? []} columns={columns} rowKey={(a) => a.id} />
      <FormModal
        title={editing === "new" ? t("Add application", "添加应用") : t("Edit application", "编辑应用")}
        open={editing !== null}
        onClose={() => setEditing(null)}
        onSubmit={async () => {
          const body = { name, allowed: allowed.split(",").map((s) => s.trim()).filter(Boolean) };
          if (editing === "new") await api.post("/weir/v1/admin/apps", body);
          else if (editing) await api.patch(`/weir/v1/admin/apps/${enc(editing.id)}`, body);
          list.reload();
        }}
      >
        <Field label={t("Name", "名称")}>
          <Input value={name} required onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label={t("Allowed models", "允许的模型")} hint={t("Comma-separated route names or patterns; * allows every route.", "逗号分隔的路由名或通配模式；* 表示全部路由。")}>
          <Input value={allowed} onChange={(e) => setAllowed(e.target.value)} />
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
            <Button small tone="danger" onClick={o}>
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
        <Button small tone="primary" onClick={() => setCreating(true)}>
          {t("Add project", "添加项目")}
        </Button>
      }
    >
      <ErrorNote error={list.error} />
      <Table rows={list.data ?? []} columns={columns} rowKey={(p) => p.id} empty={t("No projects.", "没有项目。")} />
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
