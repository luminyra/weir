import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Plus, Power, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { InlineNumber } from "@/components/inline-number";
import { PageHeader } from "@/components/page-header";
import { SelectDropdown } from "@/components/select-dropdown";
import { When } from "@/components/when";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useSession } from "@/context/session";
import { api, enc, type Member } from "@/lib/api";
import { membersQuery } from "@/lib/queries";
import { required, whole } from "@/lib/schemas";

// Members lists the people who use the gateway.
export function Members() {
  const { t } = useTranslation();
  const { me } = useSession();
  const list = useQuery(membersQuery);
  const patch = useMutation({ mutationFn: ({ m, body }: { m: Member; body: Partial<Member> }) => api.patch(`/weir/v1/admin/members/${enc(m.id)}`, body) });
  const col = columns<Member>();
  const cols = col.columns([
    col.accessor("name", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />,
      cell: ({ row: { original: m } }) => (
        <span className="flex items-center gap-2">
          <Link to="/keys" search={{ member: m.id }} className="font-medium text-link hover:underline">
            {m.name}
          </Link>
          {m.id === me.member.id && <Badge variant="outline">{t("members.you")}</Badge>}
        </span>
      ),
    }),
    col.accessor((m) => m.email ?? "", { id: "email", header: ({ column }) => <DataTableColumnHeader column={column} title={t("members.email")} />, cell: ({ getValue }) => <span className="text-muted-foreground">{getValue() || "—"}</span> }),
    col.accessor("role", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("members.role")} />,
      cell: ({ getValue }) => getValue() === "admin" ? <Badge variant="outline">{t("members.roles.admin")}</Badge> : <span className="text-muted-foreground">{t("members.roles.member")}</span>,
    }),
    col.display({ id: "state", header: t("common.state"), cell: ({ row: { original: m } }) => (m.disabled ? <Badge variant="destructive">{t("members.disabled")}</Badge> : <span className="text-muted-foreground">{t("members.active")}</span>) }),
    col.display({
      id: "concurrency",
      header: t("common.concurrency"),
      cell: ({ row: { original: m } }) => <InlineNumber label={t("common.concurrencyLimit")} value={m.max_concurrency} save={(max_concurrency) => patch.mutateAsync({ m, body: { max_concurrency } })} />,
    }),
    col.accessor("created_at", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.created")} />, sortFn: "datetime", cell: ({ getValue }) => <When value={getValue()} ago /> }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: m } }) =>
        m.id === me.member.id ? null : (
          <div className="flex justify-end gap-1.5">
            <Button size="sm" variant="outline" onClick={() => patch.mutate({ m, body: { role: m.role === "admin" ? "member" : "admin" } })}>
              {m.role === "admin" ? t("members.makeMember") : t("members.makeAdmin")}
            </Button>
            <Button size="sm" variant="outline" onClick={() => patch.mutate({ m, body: { disabled: !m.disabled } })}>
              <Power />
              {m.disabled ? t("common.enable") : t("common.disable")}
            </Button>
            <ConfirmDialog
              trigger={
                <Button size="sm" variant="destructive">
                  <Trash2 />
                  {t("common.delete")}
                </Button>
              }
              description={t("members.deleteConfirm", { name: m.name })}
              onConfirm={() => api.del(`/weir/v1/admin/members/${enc(m.id)}`)}
            />
          </div>
        ),
    }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.members")} description={t("members.description")} actions={<AddMember />} />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(m) => m.id} data={list.data} loading={list.isPending} search={t("common.search")} sorting={[{ id: "name", desc: false }]} />
      </Card>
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
      <FormField control={form.control} name="email" label={t("members.email")}>
        {(field) => <Input {...field} type="email" />}
      </FormField>
      <FormField control={form.control} name="max_concurrency" label={t("common.concurrencyLimit")} description={t("members.concurrencyHint")}>
        {(field) => <Input {...field} inputMode="numeric" placeholder="0" />}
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
    </FormDialog>
  );
}
