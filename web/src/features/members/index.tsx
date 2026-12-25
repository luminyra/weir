import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { DataTableColumnHeader } from "@luminyra/console/data-table/column-header";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { useHost } from "@luminyra/console/embed";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { columns } from "@luminyra/console/lib/table";
import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { MemberAvatar } from "@luminyra/console/member-avatar";
import { PageHeader } from "@luminyra/console/page-header";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@luminyra/console/ui/dropdown-menu";
import { Input } from "@luminyra/console/ui/input";
import { Clip, When } from "@luminyra/console/when";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Ban, ChartColumn, Download, Ellipsis, Pencil, KeyRound, List, LockKeyhole, Plus, Power, Shield, Trash2, Undo2, User } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Advanced } from "@/components/advanced";
import { InlineNumber } from "@/components/inline-number";
import { useSession } from "@/context/session";
import { api, enc, type Member } from "@/lib/api";
import { runAll } from "@/lib/bulk";
import { csv, download } from "@/lib/csv";
import { toDay } from "@/lib/format";
import { membersQuery } from "@/lib/queries";
import { required, whole } from "@/lib/schemas";

// Members lists the people who use the gateway.
export function Members() {
  const { t } = useTranslation();
  const { me, ward } = useSession();
  // Nobody signs in to a unified console with a password.
  const passwords = !useHost();
  const list = useQuery(membersQuery);
  const navigate = useNavigate();
  const [setting, setSetting] = useState<Member | null>(null);
  const [removing, setRemoving] = useState<Member | null>(null);
  const [editing, setEditing] = useState<Member | null>(null);
  const [readmitting, setReadmitting] = useState<Member | null>(null);
  const [deleting, setDeleting] = useState<Member[] | null>(null);
  const bulk = useMutation({ mutationFn: ({ items, body }: { items: Member[]; body: Partial<Member> }) => runAll(items, (m) => api.patch(`/weir/v1/admin/members/${enc(m.id)}`, body)) });
  const exportCSV = () => download(`weir-members-${toDay(new Date())}.csv`, csv(["id", "name", "email", "role", "disabled", "max_concurrency", "created_at"], (list.data ?? []).map((m) => [m.id, m.name, m.email ?? "", m.role, m.disabled ? "yes" : "", m.max_concurrency ?? 0, m.created_at])));
  const patch = useMutation({ mutationFn: ({ m, body }: { m: Member; body: Partial<Member> }) => api.patch(`/weir/v1/admin/members/${enc(m.id)}`, body) });
  const col = columns<Member>();
  const cols = col.columns([
    col.accessor("name", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />,
      cell: ({ row: { original: m } }) => (
        <>
          <span className="flex items-center gap-2">
            <MemberAvatar name={m.name} src={m.avatar} size="sm" />
            <Link to="/keys" search={{ member: m.id }} className="font-medium text-link hover:underline">
              {m.name}
            </Link>
            {m.id === me.member.id && <Badge variant="outline">{t("members.you")}</Badge>}
            {m.ward_user_id && <Badge variant="secondary">ward</Badge>}
            {m.ward_deleted && <Badge variant="outline">{t("members.wardDeleted")}</Badge>}
          </span>
          {m.email && <span className="block text-xs text-muted-foreground sm:hidden">{m.email}</span>}
        </>
      ),
    }),
    col.accessor((m) => m.email ?? "", { id: "email", meta: { className: "w-[26%] max-w-0 max-sm:hidden @max-xl/table:hidden" }, header: ({ column }) => <DataTableColumnHeader column={column} title={t("members.email")} />, cell: ({ getValue }) => <Clip max="" className="text-muted-foreground">{getValue() || "—"}</Clip> }),
    col.accessor("role", {
      meta: { className: "max-md:hidden" },
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("members.role")} />,
      cell: ({ getValue }) => getValue() === "admin" ? <Badge variant="outline">{t("members.roles.admin")}</Badge> : <Badge variant="secondary">{t("members.roles.member")}</Badge>,
    }),
    col.display({ id: "state", header: t("common.state"), cell: ({ row: { original: m } }) => (m.disabled ? <Badge variant="destructive">{t("members.disabled")}</Badge> : <Badge variant="success">{t("members.active")}</Badge>) }),
    col.display({
      id: "concurrency",
      meta: { className: "max-lg:hidden @max-[52rem]/table:hidden" },
      header: t("common.concurrency"),
      cell: ({ row: { original: m } }) => <InlineNumber zero={t("common.unlimited")} label={t("common.concurrencyLimit")} value={m.max_concurrency} save={(max_concurrency) => patch.mutateAsync({ m, body: { max_concurrency } })} />,
    }),
    col.accessor("created_at", { meta: { className: "max-lg:hidden @max-3xl/table:hidden" }, header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.created")} />, sortFn: "datetime", cell: ({ getValue }) => <When value={getValue()} ago /> }),
    col.display({
      id: "actions",
      header: () => <span className="sr-only">{t("common.actions")}</span>,
      meta: { align: "right" },
      cell: ({ row: { original: m } }) =>
        m.id === me.member.id && m.ward_user_id ? null : (
          <DropdownMenu>
            <DropdownMenuTrigger render={<Button size="icon-sm" variant="ghost" aria-label={t("members.actions", { name: m.name })} />}>
              <Ellipsis />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="min-w-44">
              <DropdownMenuItem onClick={() => setEditing(m)}>
                <Pencil />
                {t("common.edit")}
              </DropdownMenuItem>
              {(!ward || m.ward_user_id) && <DropdownMenuItem onClick={() => void navigate({ to: "/keys", search: { member: m.id, create: 1 } })}>
                <KeyRound />
                {t("members.createKey")}
              </DropdownMenuItem>}
              <DropdownMenuItem onClick={() => void navigate({ to: "/usage", search: { member: m.id, by: "model" } })}>
                <ChartColumn />
                {t("members.viewUsage")}
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => void navigate({ to: "/keys", search: { member: m.id } })}>
                <List />
                {t("members.viewKeys")}
              </DropdownMenuItem>
              {passwords && !m.ward_user_id && <DropdownMenuItem onClick={() => setSetting(m)}>
                <LockKeyhole />
                {t("login.setPassword")}
              </DropdownMenuItem>}
              {m.id !== me.member.id && <>
              <DropdownMenuGroup>
                {!(ward && m.ward_user_id) && <DropdownMenuItem onClick={() => patch.mutate({ m, body: { role: m.role === "admin" ? "member" : "admin" } })}>
                  {m.role === "admin" ? <User /> : <Shield />}
                  {m.role === "admin" ? t("members.makeMember") : t("members.makeAdmin")}
                </DropdownMenuItem>}
                <DropdownMenuItem onClick={() => patch.mutate({ m, body: { disabled: !m.disabled } })}>
                  {m.disabled ? <Power /> : <Ban />}
                  {m.disabled ? t("common.enable") : t("common.disable")}
                </DropdownMenuItem>
                {m.ward_deleted && <DropdownMenuItem onClick={() => setReadmitting(m)}>
                  <Undo2 />
                  {t("members.readmit")}
                </DropdownMenuItem>}
              </DropdownMenuGroup>
              <DropdownMenuSeparator />
              <DropdownMenuGroup>
                <DropdownMenuItem variant="destructive" onClick={() => setRemoving(m)}>
                  <Trash2 />
                  {t("common.delete")}
                </DropdownMenuItem>
              </DropdownMenuGroup>
              </>}
            </DropdownMenuContent>
          </DropdownMenu>
        ),
    }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.members")} description={ward ? t("members.wardDescription") : t("members.description")} actions={ward ? undefined : <AddMember />} />
      <Card className="py-0">
        <DataTable error={list.error} columns={cols} rowId={(m) => m.id} data={list.data} loading={list.isPending} search={t("common.search")} sorting={[{ id: "name", desc: false }]} toolbar={<Button size="sm" variant="quiet" className="ml-auto" onClick={exportCSV}><Download />{t("common.export")}</Button>} selectable={(m) => m.id !== me.member.id} bulk={(items, clear) => (
          <>
            <Button size="sm" variant="outline" disabled={bulk.isPending} onClick={() => bulk.mutate({ items, body: { disabled: true } }, { onSuccess: clear })}>
              <Ban />
              {t("common.turnOffAll")}
            </Button>
            <Button size="sm" variant="outline" disabled={bulk.isPending} onClick={() => bulk.mutate({ items, body: { disabled: false } }, { onSuccess: clear })}>
              <Power />
              {t("common.turnOnAll")}
            </Button>
            <Button size="sm" variant="destructive" onClick={() => { setDeleting(items); clear(); }}>
              <Trash2 />
              {t("common.delete")}
            </Button>
          </>
        )} />
      </Card>
      {setting && <PasswordDialog member={setting} close={() => setSetting(null)} />}
      <EditMember member={editing} onClose={() => setEditing(null)} />
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(next) => !next && setDeleting(null)}
        description={t("bulk.deleteMembers", { count: deleting?.length ?? 0 })}
        confirmLabel={t("common.delete")}
        onConfirm={() => runAll(deleting ?? [], (m) => api.del(`/weir/v1/admin/members/${enc(m.id)}`))}
      />
      <ConfirmDialog
        open={readmitting !== null}
        onOpenChange={(next) => !next && setReadmitting(null)}
        title={t("members.readmitTitle", { name: readmitting?.name ?? "" })}
        description={t("members.readmitConfirm")}
        confirmLabel={t("members.readmit")}
        onConfirm={() => api.post(`/weir/v1/admin/members/${enc(readmitting?.id ?? "")}/readmit`, { confirm: true })}
      />
      <ConfirmDialog
        open={removing !== null}
        onOpenChange={(next) => !next && setRemoving(null)}
        description={t("members.deleteConfirm", { name: removing?.name ?? "" })}
        confirmLabel={t("common.delete")}
        onConfirm={() => api.del(`/weir/v1/admin/members/${enc(removing?.id ?? "")}`)}
      />
    </>
  );
}

const schema = z.object({ name: required, email: z.union([z.literal(""), z.email()]), max_concurrency: whole(), role: z.enum(["member", "admin"]) });

type Values = z.input<typeof schema>;

const blank: Values = { name: "", email: "", max_concurrency: "", role: "member" };

function AddMember() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: blank });
  return (
    <FormDialog
      form={form}
      trigger={
        <Button>
          <Plus />
          {t("members.add")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset(blank);
        setOpen(next);
      }}
      title={t("members.add")}
      submitLabel={t("common.add")}
      done={t("common.done")}
      onSubmit={(v) => api.post("/weir/v1/admin/members", { name: v.name, role: v.role, max_concurrency: v.max_concurrency ?? 0, ...(v.email ? { email: v.email } : {}) })}
    >
      <FormField control={form.control} name="name" label={t("common.name")}>
        {(field) => <Input {...field} placeholder="alice" />}
      </FormField>
      <FormField control={form.control} name="role" label={t("members.role")}>
        {(field) => (
          <SelectDropdown
            id={field.id}
            value={field.value}
            onChange={field.onChange}
            items={[
              { value: "member", label: t("members.roles.member") },
              { value: "admin", label: t("members.adminRole") },
            ]}
          />
        )}
      </FormField>
      <Advanced invalid={!!(form.formState.errors.email || form.formState.errors.max_concurrency)}>
        <FormField control={form.control} name="email" label={t("members.email")}>
          {(field) => <Input {...field} type="email" />}
        </FormField>
        <FormField control={form.control} name="max_concurrency" label={t("common.concurrencyLimit")} description={t("members.concurrencyHint")}>
          {(field) => <Input {...field} inputMode="numeric" placeholder={t("common.unlimited")} />}
        </FormField>
      </Advanced>
    </FormDialog>
  );
}

function PasswordDialog({ member, close }: { member: Member; close: () => void }) {
  const { t } = useTranslation();
  const { me, signOut } = useSession();
  const form = useForm({
    resolver: zodResolver(z.object({ password: z.string().min(12), confirm: z.string().min(1) }).refine(v => v.password === v.confirm, { path: ["confirm"], message: t("login.mismatch") })),
    defaultValues: { password: "", confirm: "" },
  });
  return <FormDialog form={form} open onOpenChange={close} title={t("login.setPassword")} description={t("login.passwordHint", { name: member.name })}
    onSubmit={async ({ password }) => {
      await api.put(`/weir/v1/admin/members/${enc(member.id)}/password`, { password });
      if (member.id === me.member.id && !me.key) signOut();
    }}>
    <FormField control={form.control} name="password" label={t("login.password")}>
      {(field) => <Input {...field} type="password" autoComplete="new-password" />}
    </FormField>
    <FormField control={form.control} name="confirm" label={t("login.confirm")}>
      {(field) => <Input {...field} type="password" autoComplete="new-password" />}
    </FormField>
  </FormDialog>;
}

const editSchema = z.object({ name: required, email: z.union([z.literal(""), z.email()]), max_concurrency: whole() });

// EditMember changes a member's name, email and concurrency limit; the
// role and turning off are in the member's menu.
function EditMember({ member, onClose }: { member: Member | null; onClose: () => void }) {
  const { t } = useTranslation();
  const { ward } = useSession();
  const synced = !!ward && !!member?.ward_user_id;
  const values = (m: Member | null) => ({ name: m?.name ?? "", email: m?.email ?? "", max_concurrency: m?.max_concurrency ? String(m.max_concurrency) : "" });
  const form = useForm({ resolver: zodResolver(editSchema), defaultValues: values(member) });
  useResetOn(member, (m) => m && form.reset(values(m)));
  return (
    <FormDialog
      form={form}
      open={member !== null}
      onOpenChange={(next) => !next && onClose()}
      title={t("common.editTitle", { name: member?.name ?? "" })}
      description={synced ? t("members.wardNote") : undefined}
      onSubmit={(v) => api.patch(`/weir/v1/admin/members/${enc(member!.id)}`, { name: v.name, ...(synced ? {} : { email: v.email }), max_concurrency: v.max_concurrency ?? 0 })}
    >
      <FormField control={form.control} name="name" label={t("common.name")}>
        {(field) => <Input {...field} />}
      </FormField>
      <FormField control={form.control} name="email" label={t("members.email")}>
        {(field) => <Input {...field} type="email" disabled={synced} />}
      </FormField>
      <FormField control={form.control} name="max_concurrency" label={t("common.concurrencyLimit")} description={t("members.concurrencyHint")}>
        {(field) => <Input {...field} inputMode="numeric" placeholder={t("common.unlimited")} />}
      </FormField>
    </FormDialog>
  );
}
