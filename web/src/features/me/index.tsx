import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { DetailHeader } from "@luminyra/console/detail-header";
import { columns } from "@luminyra/console/lib/table";
import { MemberAvatar } from "@luminyra/console/member-avatar";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Clip } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { Ban } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";

import { RangeSelect } from "@/components/range-select";
import { SecretDialog } from "@/components/secret-dialog";
import { useSession } from "@/context/session";
import { LimitMeter, useWindowName } from "@/features/budgets/limits";
import { KeyState } from "@/features/keys/key-state";
import { CreateKey } from "@/features/me/create-key";
import { Appearance, Profile } from "@/features/me/profile";
import { type Grouping, groupings, UsageView } from "@/features/usage/usage-view";
import { api, type Budget, enc, type Key } from "@/lib/api";
import { relative } from "@/lib/format";
import { qk } from "@/lib/query-keys";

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
      <DetailHeader
        name={me.member.name}
        title={t("nav.pages.me")}
        avatar={<MemberAvatar name={me.member.name} src={me.member.avatar} className="size-12 text-lg" />}
        status={t("nav.pages.me")}
        label={t("profile.title")}
        facts={[
          [t("members.role"), me.member.role === "admin" ? t("finder.admin") : t("finder.member")],
          [t("members.email"), me.member.email],
          [t("common.application"), me.application?.name],
          ...(me.key ? [[t("common.key"), me.key.name || <span key="key" className="font-mono text-xs">{me.key.id}</span>] as [string, ReactNode]] : []),
        ]}
      />
      <ErrorAlert error={keys.error ?? budgets.error} className="mb-5" />
      <Profile />
      <div className="h-5" />
      <Appearance />
      <div className="h-5" />
      <div className={(budgets.data?.length ?? 0) > 0 ? "grid gap-5 lg:grid-cols-12" : "grid"}>
        <Section flush className="lg:col-span-7" title={t("me.keys")} description={me.key ? t("me.keySession") : undefined} action={me.key ? undefined : <CreateKey onCreated={setSecret} />}>
          <DataTable columns={cols} rowId={(k) => k.id} data={keys.data} loading={keys.isPending} />
        </Section>
        {(budgets.data?.length ?? 0) > 0 && (
          <Section className="self-start lg:col-span-5" title={t("me.budgets")}>
            <div className="flex flex-col gap-4">{budgets.data?.flatMap((b) => b.limits.map((l) => <LimitMeter key={b.subject + l.window} limit={l} label={`${subject(b)}, ${windowName(l.window)}`} />))}</div>
          </Section>
        )}
      </div>
      <div className="mt-5">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-4 px-1">
          <h2 className="text-xl font-semibold">{t("me.usage")}</h2>
          <RangeSelect />
        </div>
        <UsageView path="/weir/v1/me/usage" groups={own} filter={filter} onFilter={(search) => navigate({ search, replace: true })} />
      </div>
      <SecretDialog value={secret} onClose={() => setSecret(null)} />
    </>
  );
}
