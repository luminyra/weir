import { zodResolver } from "@hookform/resolvers/zod";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { Ban, Plus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { MemberAvatar } from "@/components/member-avatar";
import { PageHeader } from "@/components/page-header";
import { SecretDialog } from "@/components/secret-dialog";
import { Button } from "@/components/ui/button";
import { Section } from "@/components/section";
import { Input } from "@/components/ui/input";
import { useSession } from "@/context/session";
import { LimitMeter, useWindowName } from "@/features/budgets/limits";
import { KeyState } from "@/features/keys/key-state";
import { Appearance, Profile } from "@/features/me/profile";
import { type Grouping, groupings, UsageView } from "@/features/usage/usage-view";
import { api, type Budget, enc, type Key } from "@/lib/api";
import { qk } from "@/lib/query-keys";
import { relative } from "@/lib/format";
import { Clip } from "@/components/when";

const page = getRouteApi("/me");

// A member sees their own usage by these; the rest are the gateway's.
const own: Grouping[] = groupings.filter((g) => !["member", "project", "provider", "credential", "application"].includes(g));

// Me is what any key sees: its member's keys, budgets and usage.
export function Me() {
  const { t } = useTranslation();
  const { me } = useSession();
  const filter = page.useSearch();
  const navigate = page.useNavigate();
  const windowName = useWindowName();
  const keys = useQuery({ queryKey: qk.meKeys(), queryFn: () => api.get<{ keys: Key[] }>("/weir/v1/me/keys").then((r) => r.keys ?? []) });
  const budgets = useQuery({ queryKey: qk.meBudgets(), queryFn: () => api.get<{ budgets: Budget[] }>("/weir/v1/me/budgets").then((r) => r.budgets ?? []) });
  const [secret, setSecret] = useState<string | null>(null);
  // The budgets name their subjects by ID; the signed-in key knows the
  // names of its own member, key and application.
  const subject = (b: Budget) => {
    const [kind, id] = b.subject.split(":");
    if (b.name) return b.name;
    if (kind === "member" && id === me.member.id) return me.member.name;
    if (kind === "key" && id === me.key?.id) return `${t("common.key")} ${me.key.name || id}`;
    if (kind === "application" && id === me.application?.id) return `${t("common.application")} ${me.application.name}`;
    return `${kind} ${id.slice(0, 8)}`;
  };
  const col = columns<Key>();
  const cols = col.columns([
    col.accessor("name", { header: t("common.name"), cell: ({ getValue }) => <Clip max="max-w-64" className="font-medium">{getValue() || "—"}</Clip> }),
    col.accessor("id", { header: "ID", cell: ({ getValue }) => <code className="font-mono text-xs text-muted-foreground">{getValue()}</code> }),
    col.display({ id: "lastUsed", header: t("keys.lastUsed"), cell: ({ row: { original: k } }) => <span className="whitespace-nowrap text-muted-foreground">{k.last_used_at ? relative(k.last_used_at) : t("keys.never")}</span> }),
    col.display({ id: "state", header: t("common.state"), cell: ({ row }) => <KeyState k={row.original} /> }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: k } }) =>
        k.revoked_at || k.id === me.key?.id ? null : (
          <ConfirmDialog
            trigger={
              <Button size="sm" variant="quietDanger">
                <Ban data-icon="inline-start" />
                {t("keys.revoke")}
              </Button>
            }
            description={t("me.revokeConfirm", { name: k.name || k.id })}
            confirmLabel={t("keys.revoke")}
            onConfirm={() => api.del(`/weir/v1/me/keys/${enc(k.id)}`)}
          />
        ),
    }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.me")} icon={<MemberAvatar name={me.member.name} src={me.member.avatar} />} description={me.application ? t("me.whoIn", { name: me.member.name, application: me.application.name }) : me.member.name} />
      <ErrorAlert error={keys.error ?? budgets.error} className="mb-4" />
      <Profile />
      <div className="h-6" />
      <Appearance />
      <div className="h-6" />
      <div className={(budgets.data?.length ?? 0) > 0 ? "grid gap-6 lg:grid-cols-12" : "grid"}>
        <Section flush className="lg:col-span-7" title={t("me.keys")} action={<CreateKey onCreated={setSecret} />}>
          <DataTable columns={cols} rowId={(k) => k.id} data={keys.data} loading={keys.isPending} />
        </Section>
        {(budgets.data?.length ?? 0) > 0 && (
          <Section className="self-start lg:col-span-5" title={t("me.budgets")}>
            <div className="flex flex-col gap-4">{budgets.data?.flatMap((b) => b.limits.map((l) => <LimitMeter key={b.subject + l.window} limit={l} label={`${subject(b)}, ${windowName(l.window)}`} />))}</div>
          </Section>
        )}
      </div>
      <div className="mt-8">
        <h2 className="mb-4 text-title">{t("me.usage")}</h2>
        <UsageView path="/weir/v1/me/usage" groups={own} filter={filter} onFilter={(search) => navigate({ search, replace: true })} />
      </div>
      <SecretDialog value={secret} onClose={() => setSecret(null)} />
    </>
  );
}

const schema = z.object({ name: z.string().trim() });

// CreateKey makes a key of the member's own and shows its secret once.
function CreateKey({ onCreated }: { onCreated: (secret: string) => void }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: { name: "" } });
  return (
    <FormDialog
      form={form}
      trigger={
        <Button size="sm">
          <Plus data-icon="inline-start" />
          {t("keys.create")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset({ name: "" });
        setOpen(next);
      }}
      title={t("keys.create")}
      submitLabel={t("common.create")}
      done={null}
      onSubmit={async (v) => onCreated((await api.post<{ key: string }>("/weir/v1/me/keys", v)).key)}
    >
      <FormField control={form.control} name="name" label={t("common.name")}>
        {(field) => <Input {...field} placeholder="laptop" />}
      </FormField>
    </FormDialog>
  );
}
