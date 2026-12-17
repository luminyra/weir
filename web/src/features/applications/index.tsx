import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Pencil, Plus, Power, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { When } from "@/components/when";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldDescription, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { type Application, api, enc, type Project } from "@/lib/api";
import { appsQuery, projectsQuery, providersQuery } from "@/lib/queries";
import { list, required, whole } from "@/lib/schemas";

// The application keys belong to unless they name another; it cannot be
// turned off or deleted.
const defaultApp = "00000000-0000-4000-8000-000000000001";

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

const appSchema = z.object({ name: required, allowed: list, allowed_providers: z.array(z.string()), max_concurrency: whole() });

type AppValues = z.input<typeof appSchema>;

const appValues = (a?: Application): AppValues => ({ name: a?.name ?? "", allowed: a ? a.allowed.join(", ") : "*", allowed_providers: a?.allowed_providers ?? ["*"], max_concurrency: a ? String(a.max_concurrency ?? 0) : "" });

function Apps() {
  const { t } = useTranslation();
  const apps = useQuery(appsQuery);
  const providers = useQuery(providersQuery);
  const [editing, setEditing] = useState<Application | "new" | null>(null);
  const form = useForm({ resolver: zodResolver(appSchema), defaultValues: appValues() });
  const chosen = useWatch({ control: form.control, name: "allowed_providers" });
  const toggle = useMutation({ mutationFn: (a: Application) => api.patch(`/weir/v1/admin/apps/${enc(a.id)}`, { disabled: !a.disabled }) });
  const edit = (a: Application | "new") => {
    form.reset(appValues(a === "new" ? undefined : a));
    setEditing(a);
  };
  const providerNames = new Map((providers.data ?? []).map((p) => [p.id, p.name]));
  // Providers granted but since deleted stay listed, so they can be taken away.
  const grantable = [...providerNames.entries(), ...chosen.filter((id) => id !== "*" && !providerNames.has(id)).map((id): [string, string] => [id, id])];

  const col = columns<Application>();
  const cols = col.columns([
    col.accessor("name", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />, cell: ({ getValue }) => <span className="font-medium whitespace-nowrap">{getValue()}</span> }),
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
          <Button size="sm" variant="outline" onClick={() => edit(a)}>
            <Pencil />
            {t("common.edit")}
          </Button>
          {a.id !== defaultApp && (
            <>
              <Button size="sm" variant="outline" onClick={() => toggle.mutate(a)}>
                <Power />
                {a.disabled ? t("common.enable") : t("common.disable")}
              </Button>
              <ConfirmDialog
                trigger={
                  <Button size="sm" variant="destructive">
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
      <FormDialog
        form={form}
        open={editing !== null}
        onOpenChange={(next) => !next && setEditing(null)}
        title={editing === "new" ? t("applications.add") : t("applications.edit")}
        onSubmit={(v) => {
          const body = { name: v.name, allowed: v.allowed, allowed_providers: v.allowed_providers, max_concurrency: v.max_concurrency ?? 0 };
          return editing === "new" || !editing ? api.post("/weir/v1/admin/apps", body) : api.patch(`/weir/v1/admin/apps/${enc(editing.id)}`, body);
        }}
      >
        <FormField control={form.control} name="name" label={t("common.name")}>
          {(field) => <Input {...field} />}
        </FormField>
        <FormField control={form.control} name="allowed" label={t("keys.allowedModels")} description={t("applications.allowedHint")}>
          {(field) => <Input {...field} />}
        </FormField>
        <FormField control={form.control} name="allowed_providers">
          {(field) => {
            const all = field.value.includes("*");
            return (
              <FieldSet className="gap-3">
                <FieldLegend variant="label" className="mb-0">
                  {t("nav.pages.providers")}
                </FieldLegend>
                <Field orientation="horizontal">
                  <Checkbox id="providers-all" checked={all} onCheckedChange={(on) => field.onChange(on ? ["*"] : [])} />
                  <FieldLabel htmlFor="providers-all" className="font-normal">
                    {t("applications.allProviders")}
                  </FieldLabel>
                </Field>
                {!all && (
                  <>
                    <FieldDescription>{t("applications.providersHint")}</FieldDescription>
                    <ErrorAlert error={providers.error} />
                    <div className="grid max-h-40 gap-2 overflow-auto">
                      {grantable.map(([id, label]) => (
                        <Field key={id} orientation="horizontal">
                          <Checkbox id={`provider-${id}`} checked={field.value.includes(id)} onCheckedChange={(on) => field.onChange(on ? [...field.value, id] : field.value.filter((v) => v !== id))} />
                          <FieldLabel htmlFor={`provider-${id}`} className="font-normal">
                            {label}
                          </FieldLabel>
                        </Field>
                      ))}
                    </div>
                  </>
                )}
              </FieldSet>
            );
          }}
        </FormField>
        <FormField control={form.control} name="max_concurrency" label={t("common.concurrencyLimit")} description={t("applications.concurrencyHint")}>
          {(field) => <Input {...field} inputMode="numeric" placeholder="0" />}
        </FormField>
      </FormDialog>
    </Card>
  );
}

const projectSchema = z.object({ name: required });

function Projects() {
  const { t } = useTranslation();
  const projects = useQuery(projectsQuery);
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(projectSchema), defaultValues: { name: "" } });
  const col = columns<Project>();
  const cols = col.columns([
    col.accessor("name", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />, cell: ({ getValue }) => <span className="font-medium">{getValue()}</span> }),
    col.accessor("created_at", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.created")} />, sortFn: "datetime", cell: ({ getValue }) => <When value={getValue()} ago /> }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: p } }) => (
        <ConfirmDialog
          trigger={
            <Button size="sm" variant="destructive">
              <Trash2 />
              {t("common.delete")}
            </Button>
          }
          description={t("applications.deleteProject", { name: p.name })}
          onConfirm={() => api.del(`/weir/v1/admin/projects/${enc(p.id)}`)}
        />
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
    </Card>
  );
}
