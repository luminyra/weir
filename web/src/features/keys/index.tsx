import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { Ban, Plus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ComboboxDropdown } from "@/components/combobox-dropdown";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { DatePicker } from "@/components/date-picker";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { InlineNumber } from "@/components/inline-number";
import { PageHeader } from "@/components/page-header";
import { SecretDialog } from "@/components/secret-dialog";
import { SelectDropdown } from "@/components/select-dropdown";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { useSession } from "@/context/session";
import { type Application, api, enc, type Key } from "@/lib/api";
import { relative, toDay } from "@/lib/format";
import { appsQuery, keysQuery, membersQuery, projectsQuery } from "@/lib/queries";
import { list, required, whole } from "@/lib/schemas";

import { KeyState } from "./key-state";

const page = getRouteApi("/admin/keys");

// Keys lists the API keys clients use, of everyone or of one member.
export function Keys() {
  const { t } = useTranslation();
  const { me } = useSession();
  const { member = "" } = page.useSearch();
  const navigate = page.useNavigate();
  const members = useQuery(membersQuery);
  const apps = useQuery(appsQuery);
  const keys = useQuery(keysQuery(member));
  const [secret, setSecret] = useState<string | null>(null);
  const patch = useMutation({ mutationFn: ({ k, body }: { k: Key; body: Record<string, unknown> }) => api.patch(`/weir/v1/admin/keys/${enc(k.id)}`, body) });
  const memberName = (id: string) => members.data?.find((m) => m.id === id)?.name ?? id.slice(0, 8);
  const appName = (id: string) => apps.data?.find((a) => a.id === id)?.name ?? id.slice(0, 8);
  const scope = (k: Key) => {
    if (k.deny_all) return t("keys.noModels");
    const grants = apps.data?.find((a) => a.id === k.application_id)?.allowed;
    if (grants?.length === 0) return t("keys.noModels");
    if (k.allowed?.length) return k.allowed.join(", ");
    if (grants?.includes("*")) return t("keys.allModels");
    return grants?.join(", ") ?? t("keys.inherits");
  };

  const col = columns<Key>();
  const cols = col.columns([
    col.accessor("name", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />, cell: ({ row: { original: k }, getValue }) => (
        <>
          <span className="font-medium whitespace-nowrap">{getValue() || "—"}</span>
          <span className="block text-xs text-muted-foreground md:hidden">
            {memberName(k.member_id)}, {appName(k.application_id)}
          </span>
        </>
      ) }),
    col.accessor("id", { header: "ID", enableSorting: false, meta: { className: "max-xl:hidden" }, cell: ({ getValue }) => <code className="font-mono text-xs text-muted-foreground">{getValue()}</code> }),
    col.accessor((k) => memberName(k.member_id), { id: "member", header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.member")} />, meta: { className: "whitespace-nowrap max-md:hidden" } }),
    col.accessor((k) => appName(k.application_id), { id: "application", header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.application")} />, meta: { className: "whitespace-nowrap max-md:hidden" } }),
    col.accessor(scope, {
      id: "scope",
      header: t("keys.scope"),
      meta: { className: "min-w-48 max-lg:hidden" },
      cell: ({ row: { original: k }, getValue }) => (
        <span className="flex flex-wrap items-center gap-1">
          {k.admin && <Badge variant="outline">{t("keys.admin")}</Badge>}
          <span className="text-muted-foreground">{getValue()}</span>
          {k.rpm ? <Badge variant="secondary">{k.rpm} rpm</Badge> : null}
          {k.tpm ? <Badge variant="secondary">{k.tpm} tpm</Badge> : null}
        </span>
      ),
    }),
    col.display({
      id: "concurrency",
      meta: { className: "max-lg:hidden" },
      header: t("common.concurrency"),
      cell: ({ row: { original: k } }) => <InlineNumber label={t("common.concurrencyLimit")} value={k.max_concurrency} save={(max_concurrency) => patch.mutateAsync({ k, body: { max_concurrency } })} />,
    }),
    col.accessor((k) => k.last_used_at ?? "", {
      id: "lastUsed",
      meta: { className: "max-sm:hidden" },
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("keys.lastUsed")} />,
      cell: ({ getValue }) => <span className="whitespace-nowrap text-muted-foreground">{getValue() ? relative(getValue()) : t("keys.never")}</span>,
    }),
    col.display({ id: "state", header: t("common.state"), cell: ({ row }) => <KeyState k={row.original} /> }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: k } }) =>
        k.revoked_at || k.id === me.key?.id ? null : (
          <ConfirmDialog
            trigger={
              <Button size="sm" variant="destructive">
                <Ban />
                <span className="max-sm:sr-only">{t("keys.revoke")}</span>
              </Button>
            }
            description={t("keys.revokeConfirm", { name: k.name || k.id })}
            confirmLabel={t("keys.revoke")}
            onConfirm={() => api.patch(`/weir/v1/admin/keys/${enc(k.id)}`, { revoked: true })}
          />
        ),
    }),
  ]);
  return (
    <>
      <PageHeader
        title={t("nav.pages.keys")}
        description={t("keys.description")}
        actions={
          <>
            <ComboboxDropdown
              className="w-48"
              aria-label={t("common.member")}
              placeholder={t("keys.allMembers")}
              value={member}
              onChange={(v) => void navigate({ search: { member: v || undefined }, replace: true })}
              items={(members.data ?? []).map((m) => ({ value: m.id, label: m.name }))}
            />
            <CreateKey member={member} apps={apps.data ?? []} onCreated={setSecret} />
          </>
        }
      />
      <ErrorAlert error={keys.error} className="mb-4" />
      <Card className="py-0">
        <DataTable key={member} columns={cols} rowId={(k) => k.id} data={keys.data} loading={keys.isPending} search={t("common.search")} empty={t("keys.empty")} />
      </Card>
      <SecretDialog value={secret} onClose={() => setSecret(null)} />
    </>
  );
}

const schema = z.object({
  name: z.string().trim(),
  member: required,
  application: z.string(),
  project: z.string(),
  expires: z.string(),
  allowed: list,
  rpm: whole(),
  tpm: whole(),
  max_concurrency: whole(),
  admin: z.boolean(),
});

type Values = z.input<typeof schema>;

const blank = (member: string): Values => ({ name: "", member, application: "", project: "", expires: "", allowed: "", rpm: "", tpm: "", max_concurrency: "", admin: false });

// CreateKey makes a key and shows its secret once.
function CreateKey({ member, apps, onCreated }: { member: string; apps: Application[]; onCreated: (secret: string) => void }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const members = useQuery(membersQuery);
  const projects = useQuery({ ...projectsQuery, enabled: open });
  const form = useForm({ resolver: zodResolver(schema), defaultValues: blank(member) });
  return (
    <FormDialog
      form={form}
      trigger={
        <Button>
          <Plus />
          {t("keys.create")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset(blank(member));
        setOpen(next);
      }}
      title={t("keys.create")}
      submitLabel={t("common.create")}
      done={null}
      onSubmit={async (v) => {
        const body: Record<string, unknown> = { name: v.name, member: v.member };
        if (v.application) body.application = v.application;
        if (v.project) body.project = v.project;
        if (v.allowed.length) body.allowed = v.allowed;
        if (v.rpm) body.rpm = v.rpm;
        if (v.tpm) body.tpm = v.tpm;
        if (v.max_concurrency) body.max_concurrency = v.max_concurrency;
        // A key expires at the end of its last day, in the admin's time.
        if (v.expires) body.expires_at = new Date(`${v.expires}T23:59:59`).toISOString();
        if (v.admin) body.admin = true;
        const r = await api.post<{ key: string }>("/weir/v1/admin/keys", body);
        onCreated(r.key);
      }}
    >
      <FormField control={form.control} name="name" label={t("common.name")}>
        {(field) => <Input {...field} placeholder="laptop" />}
      </FormField>
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField control={form.control} name="member" label={t("common.member")}>
          {(field) => (
            <ComboboxDropdown id={field.id} aria-invalid={field["aria-invalid"]} placeholder={t("keys.chooseMember")} value={field.value} onChange={field.onChange} items={(members.data ?? []).map((m) => ({ value: m.id, label: m.name }))} />
          )}
        </FormField>
        <FormField control={form.control} name="application" label={t("common.application")}>
          {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={[{ value: "", label: t("keys.defaultApp") }, ...apps.map((a) => ({ value: a.id, label: a.name }))]} />}
        </FormField>
        <FormField control={form.control} name="project" label={t("common.project")}>
          {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={[{ value: "", label: t("common.none") }, ...(projects.data ?? []).map((p) => ({ value: p.id, label: p.name }))]} />}
        </FormField>
        <FormField control={form.control} name="expires" label={t("keys.expiresAt")}>
          {(field) => <DatePicker id={field.id} value={field.value} onChange={field.onChange} from={toDay(new Date())} clearable placeholder={t("keys.neverExpires")} />}
        </FormField>
      </div>
      <FormField control={form.control} name="allowed" label={t("keys.allowedModels")} description={t("keys.allowedHint")}>
        {(field) => <Input {...field} placeholder="sonnet, gpt-*" />}
      </FormField>
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField control={form.control} name="rpm" label={t("keys.rpm")}>
          {(field) => <Input {...field} inputMode="numeric" />}
        </FormField>
        <FormField control={form.control} name="tpm" label={t("keys.tpm")}>
          {(field) => <Input {...field} inputMode="numeric" />}
        </FormField>
      </div>
      <FormField control={form.control} name="max_concurrency" label={t("common.concurrencyLimit")} description={t("keys.concurrencyHint")}>
        {(field) => <Input {...field} inputMode="numeric" placeholder="0" />}
      </FormField>
      <FormField control={form.control} name="admin">
        {(field) => (
          <div className="flex items-center gap-2">
            <Switch id={field.id} checked={field.value} onCheckedChange={field.onChange} />
            <Label htmlFor={field.id}>{t("keys.adminKey")}</Label>
          </div>
        )}
      </FormField>
    </FormDialog>
  );
}
