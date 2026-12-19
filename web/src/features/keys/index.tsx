import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { ArrowRightLeft, Ban, CircleCheck, CircleSlash, Download, Pencil, Plus } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";
import { cn } from "cn";

import { ComboboxDropdown } from "@/components/combobox-dropdown";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { DatePicker } from "@/components/date-picker";
import { ErrorAlert } from "@/components/error-alert";
import { Advanced } from "@/components/advanced";
import { TagInput } from "@/components/tag-input";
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
import { useResetOn } from "@/hooks/use-reset-on";
import { type Application, api, enc, type Key } from "@/lib/api";
import { runAll } from "@/lib/bulk";
import { csv, download } from "@/lib/csv";
import { relative, toDay } from "@/lib/format";
import { appsQuery, keysQuery, membersQuery, projectsQuery, routesQuery } from "@/lib/queries";
import { list, required, whole } from "@/lib/schemas";

import { KeyState } from "./key-state";

const page = getRouteApi("/admin/keys");

// Keys lists the API keys clients use, of everyone or of one member.
export function Keys() {
  const { t } = useTranslation();
  const { me } = useSession();
  const { member = "", create } = page.useSearch();
  const navigate = page.useNavigate();
  const members = useQuery(membersQuery);
  const apps = useQuery(appsQuery);
  const keys = useQuery(keysQuery(member));
  const [secret, setSecret] = useState<string | null>(null);
  const [editing, setEditing] = useState<Key | null>(null);
  const [moving, setMoving] = useState<Key[] | null>(null);
  const [revoking, setRevoking] = useState<Key[] | null>(null);
  const bulk = useMutation({ mutationFn: ({ items, body }: { items: Key[]; body: Record<string, unknown> }) => runAll(items, (k) => api.patch(`/weir/v1/admin/keys/${enc(k.id)}`, body)) });
  const exportCSV = () =>
    download(
      `weir-keys-${toDay(new Date())}.csv`,
      csv(
        ["id", "name", "member", "application", "scope", "rpm", "tpm", "max_concurrency", "expires_at", "last_used_at", "revoked_at"],
        (keys.data ?? []).map((k) => [k.id, k.name, memberName(k.member_id), appName(k.application_id), scope(k), k.rpm, k.tpm, k.max_concurrency ?? 0, k.expires_at ?? "", k.last_used_at ?? "", k.revoked_at ?? ""]),
      ),
    );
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
      cell: ({ row: { original: k } }) => <InlineNumber zero={t("common.unlimited")} label={t("common.concurrencyLimit")} value={k.max_concurrency} save={(max_concurrency) => patch.mutateAsync({ k, body: { max_concurrency } })} />,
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
        k.revoked_at ? null : (
          <div className="flex justify-end gap-1">
          <Button size="sm" variant="quiet" onClick={() => setEditing(k)}>
            <Pencil />
            <span className="max-sm:sr-only">{t("common.edit")}</span>
          </Button>
          {k.id !== me.key?.id && (
            <Button size="sm" variant="quiet" onClick={() => setMoving([k])}>
              <ArrowRightLeft />
              <span className="max-sm:sr-only">{t("keys.move")}</span>
            </Button>
          )}
          {k.id !== me.key?.id && (
            <Button size="sm" variant="quiet" disabled={patch.isPending} onClick={() => patch.mutate({ k, body: { disabled: !k.disabled } })}>
              {k.disabled ? <CircleCheck /> : <CircleSlash />}
              <span className="max-sm:sr-only">{k.disabled ? t("keys.enableKeys") : t("keys.disableKeys")}</span>
            </Button>
          )}
          {k.id !== me.key?.id && <ConfirmDialog
            trigger={
              <Button size="sm" variant="quietDanger">
                <Ban />
                <span className="max-sm:sr-only">{t("keys.revoke")}</span>
              </Button>
            }
            description={t("keys.revokeConfirm", { name: k.name || k.id })}
            confirmLabel={t("keys.revoke")}
            onConfirm={() => api.patch(`/weir/v1/admin/keys/${enc(k.id)}`, { revoked: true })}
          />}
          </div>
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
            <CreateKey member={member} apps={apps.data ?? []} onCreated={setSecret} autoOpen={create === 1} onOpened={() => void navigate({ search: { member: member || undefined }, replace: true })} />
          </>
        }
      />
      <ErrorAlert error={keys.error} className="mb-4" />
      <Card className="py-0">
        <DataTable key={member} columns={cols} rowId={(k) => k.id} data={keys.data} loading={keys.isPending} search={t("common.search")} empty={t("keys.empty")}  toolbar={<Button size="sm" variant="quiet" className="ml-auto" onClick={exportCSV}><Download />{t("common.export")}</Button>} selectable={(k) => !k.revoked_at && k.id !== me.key?.id} bulk={(items, clear) => (
          <>
            <Button size="sm" variant="outline" onClick={() => setMoving(items)}>
              <ArrowRightLeft />
              {t("keys.move")}
            </Button>
            <Button size="sm" variant="outline" disabled={bulk.isPending} onClick={() => bulk.mutate({ items, body: { disabled: true } }, { onSuccess: clear })}>
              <CircleSlash />
              {t("keys.disableKeys")}
            </Button>
            <Button size="sm" variant="outline" disabled={bulk.isPending} onClick={() => bulk.mutate({ items, body: { disabled: false } }, { onSuccess: clear })}>
              <CircleCheck />
              {t("keys.enableKeys")}
            </Button>
            <Button size="sm" variant="destructive" onClick={() => { setRevoking(items); clear(); }}>
              <Ban />
              {t("keys.revoke")}
            </Button>
          </>
        )} />
      </Card>
      <SecretDialog value={secret} onClose={() => setSecret(null)} />
      <MoveKeys keys={moving} onClose={() => setMoving(null)} />
      <ConfirmDialog
        open={revoking !== null}
        onOpenChange={(next) => !next && setRevoking(null)}
        description={t("bulk.revokeConfirm", { count: revoking?.length ?? 0 })}
        confirmLabel={t("keys.revoke")}
        onConfirm={() => runAll(revoking ?? [], (k) => api.patch(`/weir/v1/admin/keys/${enc(k.id)}`, { revoked: true }))}
      />
      <EditKey k={editing} own={editing?.id === me.key?.id} appName={appName} onClose={() => setEditing(null)} />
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
function CreateKey({ member, apps, onCreated, autoOpen, onOpened }: { member: string; apps: Application[]; onCreated: (secret: string) => void; autoOpen?: boolean; onOpened?: () => void }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const members = useQuery(membersQuery);
  const projects = useQuery({ ...projectsQuery, enabled: open });
  const routes = useQuery({ ...routesQuery, enabled: open });
  const form = useForm({ resolver: zodResolver(schema), defaultValues: blank(member) });
  // Opened from a member's menu or ?create=1: open once with the member
  // picked. onOpened is a new function each render, so a ref keeps the
  // effect from opening the dialog again before the URL drops create.
  const opened = useRef(false);
  useEffect(() => {
    if (!autoOpen) {
      opened.current = false;
      return;
    }
    if (opened.current) return;
    opened.current = true;
    form.reset(blank(member));
    setOpen(true);
    onOpened?.();
  }, [autoOpen, onOpened, form, member]);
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
      </div>
      <Advanced invalid={!!(form.formState.errors.rpm || form.formState.errors.tpm || form.formState.errors.max_concurrency)} summary={t("keys.advancedSummary")}>
        <div className="grid gap-4 sm:grid-cols-2">
          <FormField control={form.control} name="project" label={t("common.project")}>
            {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={[{ value: "", label: t("common.none") }, ...(projects.data ?? []).map((p) => ({ value: p.id, label: p.name }))]} />}
          </FormField>
          <FormField control={form.control} name="expires" label={t("keys.expiresAt")}>
            {(field) => <DatePicker id={field.id} value={field.value} onChange={field.onChange} from={toDay(new Date())} clearable placeholder={t("keys.neverExpires")} />}
          </FormField>
        </div>
        <FormField control={form.control} name="allowed" label={t("keys.allowedModels")} description={t("keys.allowedHint")}>
          {(field) => <TagInput id={field.id} value={field.value} onChange={field.onChange} mono placeholder={t("keys.allowedPlaceholder")} suggestions={(routes.data ?? []).map((r) => ({ value: r.name }))} />}
        </FormField>
        <div className="grid gap-4 sm:grid-cols-3">
          <FormField control={form.control} name="rpm" label={t("keys.rpm")}>
            {(field) => <Input {...field} inputMode="numeric" />}
          </FormField>
          <FormField control={form.control} name="tpm" label={t("keys.tpm")}>
            {(field) => <Input {...field} inputMode="numeric" />}
          </FormField>
          <FormField control={form.control} name="max_concurrency" label={t("common.concurrencyLimit")}>
          {(field) => <Input {...field} inputMode="numeric" placeholder="0" />}
        </FormField>
        </div>
        <FormField control={form.control} name="admin">
          {(field) => (
            <div className="flex items-center gap-2">
              <Switch id={field.id} checked={field.value} onCheckedChange={field.onChange} />
              <Label htmlFor={field.id}>{t("keys.adminKey")}</Label>
            </div>
          )}
        </FormField>
      </Advanced>
    </FormDialog>
  );
}

const editSchema = z.object({
  name: z.string().trim(),
  project: z.string(),
  expires: z.string(),
  // scope is where the key's models come from: its application's grant,
  // its own list, or none at all.
  scope: z.enum(["inherit", "list", "none"]),
  allowed: list,
  rpm: whole(),
  tpm: whole(),
  max_concurrency: whole(),
  admin: z.boolean(),
  disabled: z.boolean(),
});

type EditValues = z.input<typeof editSchema>;

const day = (iso?: string) => (iso ? toDay(new Date(iso)) : "");

const editValues = (k: Key): EditValues => ({
  name: k.name,
  project: k.project_id ?? "",
  expires: day(k.expires_at),
  scope: k.deny_all ? "none" : k.allowed?.length ? "list" : "inherit",
  allowed: (k.allowed ?? []).join(", "),
  rpm: k.rpm ? String(k.rpm) : "",
  tpm: k.tpm ? String(k.tpm) : "",
  max_concurrency: k.max_concurrency ? String(k.max_concurrency) : "",
  admin: k.admin,
  disabled: !!k.disabled,
});

// EditKey changes everything about a key but its secret, its member and
// its application: name, project, expiry, the models it may call, its
// rate and concurrency limits and whether it is an admin key.
function EditKey({ k, own, appName, onClose }: { k: Key | null; own: boolean; appName: (id: string) => string; onClose: () => void }) {
  const { t } = useTranslation();
  const projects = useQuery({ ...projectsQuery, enabled: !!k });
  const routes = useQuery({ ...routesQuery, enabled: !!k });
  const form = useForm({ resolver: zodResolver(editSchema), defaultValues: k ? editValues(k) : undefined });
  useResetOn(k, (x) => x && form.reset(editValues(x)));
  const scope = useWatch({ control: form.control, name: "scope" });
  return (
    <FormDialog
      form={form}
      open={k !== null}
      onOpenChange={(next) => !next && onClose()}
      title={t("common.editTitle", { name: k?.name || k?.id })}
      description={k ? t("keys.editNote", { application: appName(k.application_id) }) : undefined}
      onSubmit={(v) => {
        const body: Record<string, unknown> = {
          name: v.name,
          project: v.project,
          rpm: v.rpm ?? 0,
          tpm: v.tpm ?? 0,
          max_concurrency: v.max_concurrency ?? 0,
          expires_at: v.expires ? new Date(`${v.expires}T23:59:59`).toISOString() : "",
        };
        if (!own) body.admin = v.admin;
        if (!own && v.disabled !== !!k!.disabled) body.disabled = v.disabled;
        if (v.scope === "inherit") body.inherit = true;
        else body.allowed = v.scope === "none" ? [] : v.allowed;
        return api.patch(`/weir/v1/admin/keys/${enc(k!.id)}`, body);
      }}
    >
      <FormField control={form.control} name="name" label={t("common.name")}>
        {(field) => <Input {...field} />}
      </FormField>
      <FormField control={form.control} name="scope" label={t("keys.scope")}>
        {(field) => (
          <div className="grid gap-2 sm:grid-cols-3">
            {(["inherit", "list", "none"] as const).map((s) => (
              <button
                key={s}
                type="button"
                aria-pressed={field.value === s}
                onClick={() => field.onChange(s)}
                className={cn("flex flex-col items-start gap-0.5 rounded-xl border p-3 text-left outline-ring transition-colors focus-visible:outline-2", field.value === s ? "border-primary bg-brand-wash/60" : "hover:bg-muted/50")}
              >
                <span className="text-sm font-medium">{t(`keys.scopes.${s}`)}</span>
                <span className="text-xs text-muted-foreground">{t(`keys.scopeHints.${s}`)}</span>
              </button>
            ))}
          </div>
        )}
      </FormField>
      {scope === "list" && (
        <FormField control={form.control} name="allowed" label={t("keys.allowedModels")}>
          {(field) => <TagInput id={field.id} value={field.value} onChange={field.onChange} mono placeholder={t("keys.allowedPlaceholder")} suggestions={(routes.data ?? []).map((r) => ({ value: r.name }))} />}
        </FormField>
      )}
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField control={form.control} name="project" label={t("common.project")}>
          {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={[{ value: "", label: t("common.none") }, ...(projects.data ?? []).map((p) => ({ value: p.id, label: p.name }))]} />}
        </FormField>
        <FormField control={form.control} name="expires" label={t("keys.expiresAt")}>
          {(field) => <DatePicker id={field.id} value={field.value} onChange={field.onChange} from={toDay(new Date())} clearable placeholder={t("keys.neverExpires")} />}
        </FormField>
      </div>
      <div className="grid gap-4 sm:grid-cols-3">
        <FormField control={form.control} name="rpm" label={t("keys.rpm")}>
          {(field) => <Input {...field} inputMode="numeric" placeholder={t("common.unlimited")} />}
        </FormField>
        <FormField control={form.control} name="tpm" label={t("keys.tpm")}>
          {(field) => <Input {...field} inputMode="numeric" placeholder={t("common.unlimited")} />}
        </FormField>
        <FormField control={form.control} name="max_concurrency" label={t("common.concurrencyLimit")}>
          {(field) => <Input {...field} inputMode="numeric" placeholder={t("common.unlimited")} />}
        </FormField>
      </div>
      {!own && (
        <FormField control={form.control} name="admin">
          {(field) => (
            <div className="flex items-center gap-2">
              <Switch id={field.id} checked={field.value} onCheckedChange={field.onChange} />
              <Label htmlFor={field.id}>{t("keys.adminKey")}</Label>
            </div>
          )}
        </FormField>
      )}
      {!own && (
        <FormField control={form.control} name="disabled" description={t("keys.disabledHint")}>
          {(field) => (
            <div className="flex items-center gap-2">
              <Switch id={field.id} checked={field.value} onCheckedChange={field.onChange} />
              <Label htmlFor={field.id}>{t("keys.disabled")}</Label>
            </div>
          )}
        </FormField>
      )}
    </FormDialog>
  );
}

const moveSchema = z.object({ member: z.string(), application: z.string() });

// MoveKeys gives keys to another member or application. The secrets stay,
// so their clients go on working; usage from then on counts for the new
// owner. Left blank, a field keeps what each key has.
function MoveKeys({ keys, onClose }: { keys: Key[] | null; onClose: () => void }) {
  const { t } = useTranslation();
  const members = useQuery({ ...membersQuery, enabled: !!keys });
  const apps = useQuery({ ...appsQuery, enabled: !!keys });
  const form = useForm({ resolver: zodResolver(moveSchema), defaultValues: { member: "", application: "" } });
  useResetOn(keys, (x) => x && form.reset({ member: "", application: "" }));
  const one = keys?.length === 1 ? keys[0] : undefined;
  return (
    <FormDialog
      form={form}
      open={keys !== null}
      onOpenChange={(next) => !next && onClose()}
      title={one ? t("keys.moveTitle", { name: one.name || one.id }) : t("keys.moveMany", { count: keys?.length ?? 0 })}
      description={t("keys.moveNote")}
      submitLabel={t("keys.move")}
      done={null}
      onSubmit={async (v) => {
        const body: Record<string, string> = {};
        if (v.member) body.member = v.member;
        if (v.application) body.application = v.application;
        if (Object.keys(body).length) await runAll(keys ?? [], (k) => api.patch(`/weir/v1/admin/keys/${enc(k.id)}`, body));
      }}
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField control={form.control} name="member" label={t("common.member")}>
          {(field) => <ComboboxDropdown id={field.id} placeholder={t("keys.keepMember")} value={field.value} onChange={field.onChange} items={(members.data ?? []).filter((m) => !m.disabled).map((m) => ({ value: m.id, label: m.name }))} />}
        </FormField>
        <FormField control={form.control} name="application" label={t("common.application")}>
          {(field) => <ComboboxDropdown id={field.id} placeholder={t("keys.keepApp")} value={field.value} onChange={field.onChange} items={(apps.data ?? []).map((a) => ({ value: a.id, label: a.name }))} />}
        </FormField>
      </div>
    </FormDialog>
  );
}
