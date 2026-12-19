import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Pencil, Plus, Power, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { RenameDialog } from "@/components/rename-dialog";
import { AppEditor } from "./app-editor";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { When } from "@/components/when";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { type Application, api, enc, type Project } from "@/lib/api";
import { appsQuery, projectsQuery, providersQuery } from "@/lib/queries";
import { required } from "@/lib/schemas";

// The application keys belong to unless they name another; it cannot be
// turned off or deleted.
export const defaultApp = "00000000-0000-4000-8000-000000000001";

// Applications shows the applications that grant models to their keys,
// and the projects that group keys for usage and budgets.
export function Applications() {
  const { t } = useTranslation();
  return (
    <>
      <PageHeader title={t("nav.pages.applications")} description={t("applications.description")} />
      <div className="flex flex-col gap-6">
        <Apps />
        <Projects />
      </div>
    </>
  );
}

function Apps() {
  const { t } = useTranslation();
  const apps = useQuery(appsQuery);
  const providers = useQuery(providersQuery);
  const [editing, setEditing] = useState<Application | "new" | null>(null);
  const toggle = useMutation({ mutationFn: (a: Application) => api.patch(`/weir/v1/admin/apps/${enc(a.id)}`, { disabled: !a.disabled }) });
  const edit = (a: Application | "new") => setEditing(a);
  const providerNames = new Map((providers.data ?? []).map((p) => [p.id, p.name]));

  const col = columns<Application>();
  const cols = col.columns([
    col.accessor("name", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />, cell: ({ row: { original: a } }) => <Link to="/applications/$id" params={{ id: a.id }} className="font-medium whitespace-nowrap text-link hover:underline">{a.name}</Link> }),
    col.accessor((a) => a.allowed.join(", "), { id: "models", header: t("applications.models"), meta: { className: "min-w-40" }, cell: ({ getValue }) => <span className="text-muted-foreground">{getValue() || t("common.none")}</span> }),
    col.accessor(
      (a) => {
        const ids = a.allowed_providers ?? ["*"];
        return ids.includes("*") ? t("applications.all") : ids.map((id) => providerNames.get(id) ?? id).join(", ") || t("common.none");
      },
      { id: "providers", header: t("nav.pages.providers"), meta: { className: "min-w-40" } },
    ),
    col.accessor((a) => a.max_concurrency ?? 0, { id: "concurrency", header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.concurrency")} />, cell: ({ getValue }) => getValue() || t("applications.unlimited") }),
    col.display({ id: "state", header: t("common.state"), cell: ({ row: { original: a } }) => (a.disabled ? <Badge variant="destructive">{t("members.disabled")}</Badge> : <span className="text-muted-foreground">{t("members.active")}</span>) }),
    col.accessor("created_at", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.created")} />, sortFn: "datetime", cell: ({ getValue }) => <When value={getValue()} ago /> }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: a } }) => (
        <div className="flex justify-end gap-1.5">
          <Button size="sm" variant="quiet" onClick={() => edit(a)}>
            <Pencil />
            {t("common.edit")}
          </Button>
          {a.id !== defaultApp && (
            <>
              <Button size="sm" variant="quiet" onClick={() => toggle.mutate(a)}>
                <Power />
                {a.disabled ? t("common.enable") : t("common.disable")}
              </Button>
              <ConfirmDialog
                trigger={
                  <Button size="sm" variant="quietDanger">
                    <Trash2 />
                    {t("common.delete")}
                  </Button>
                }
                description={t("applications.deleteConfirm", { name: a.name })}
                onConfirm={() => api.del(`/weir/v1/admin/apps/${enc(a.id)}`)}
              />
            </>
          )}
        </div>
      ),
    }),
  ]);
  return (
    <Card className="pb-0">
      <CardHeader>
        <CardTitle>{t("applications.apps")}</CardTitle>
        <CardAction>
          <Button size="sm" onClick={() => edit("new")}>
            <Plus />
            {t("applications.add")}
          </Button>
        </CardAction>
      </CardHeader>
      <div className="border-t">
        <ErrorAlert error={apps.error} className="m-4 w-auto" />
        <DataTable columns={cols} rowId={(a) => a.id} data={apps.data} loading={apps.isPending} sorting={[{ id: "name", desc: false }]} />
      </div>
      <AppEditor editing={editing} onClose={() => setEditing(null)} />
    </Card>
  );
}

const projectSchema = z.object({ name: required });

function Projects() {
  const { t } = useTranslation();
  const projects = useQuery(projectsQuery);
  const [open, setOpen] = useState(false);
  const [renaming, setRenaming] = useState<Project | null>(null);
  const form = useForm({ resolver: zodResolver(projectSchema), defaultValues: { name: "" } });
  const col = columns<Project>();
  const cols = col.columns([
    col.accessor("name", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />, cell: ({ getValue }) => <span className="font-medium">{getValue()}</span> }),
    col.accessor("created_at", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.created")} />, sortFn: "datetime", cell: ({ getValue }) => <When value={getValue()} ago /> }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: p } }) => (
        <div className="flex justify-end gap-1">
        <Button size="sm" variant="quiet" onClick={() => setRenaming(p)}>
          <Pencil />
          {t("common.rename")}
        </Button>
        <ConfirmDialog
          trigger={
            <Button size="sm" variant="quietDanger">
              <Trash2 />
              {t("common.delete")}
            </Button>
          }
          description={t("applications.deleteProject", { name: p.name })}
          onConfirm={() => api.del(`/weir/v1/admin/projects/${enc(p.id)}`)}
        />
        </div>
      ),
    }),
  ]);
  return (
    <Card className="pb-0">
      <CardHeader>
        <CardTitle>{t("applications.projects")}</CardTitle>
        <CardAction>
          <FormDialog
            form={form}
            trigger={
              <Button size="sm">
                <Plus />
                {t("applications.addProject")}
              </Button>
            }
            open={open}
            onOpenChange={(next) => {
              if (next) form.reset({ name: "" });
              setOpen(next);
            }}
            title={t("applications.addProject")}
            submitLabel={t("common.add")}
            done={t("common.done")}
            onSubmit={(v) => api.post("/weir/v1/admin/projects", v)}
          >
            <FormField control={form.control} name="name" label={t("common.name")}>
              {(field) => <Input {...field} />}
            </FormField>
          </FormDialog>
        </CardAction>
      </CardHeader>
      <div className="border-t">
        <ErrorAlert error={projects.error} className="m-4 w-auto" />
        <DataTable columns={cols} rowId={(p) => p.id} data={projects.data} loading={projects.isPending} empty={t("applications.noProjects")} sorting={[{ id: "name", desc: false }]} />
      </div>
      <RenameDialog target={renaming} current={renaming?.name ?? ""} title={t("common.renameTitle", { name: renaming?.name ?? "" })} save={(name) => api.patch(`/weir/v1/admin/projects/${enc(renaming!.id)}`, { name })} onClose={() => setRenaming(null)} />
    </Card>
  );
}
