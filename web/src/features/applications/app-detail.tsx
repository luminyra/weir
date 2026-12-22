import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { ChartColumn, KeyRound, Pencil, Power, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { BarList } from "@/components/charts/bar-list";
import { type Row, TimeChart } from "@/components/charts/time-chart";
import { ErrorAlert } from "@/components/error-alert";
import { PageHeader } from "@/components/page-header";
import { PolicyName } from "@/components/policy-select";
import { chartHeight, Figure, Figures, Section } from "@/components/section";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { RowMenu } from "@/components/row-menu";
import { api, enc } from "@/lib/api";
import { count, dayAfter, days, money, percent, utcDay } from "@/lib/format";
import { appsQuery, keysQuery, membersQuery, providersQuery, usageQuery } from "@/lib/queries";
import { fromOf } from "@/lib/range";

import { AppEditor } from "./app-editor";
import { defaultApp } from "./index";
import { Activity, CircleDollarSign, TriangleAlert } from "lucide-react";

const page = getRouteApi("/admin/applications/$id");
const span = 30;

// AppDetail is one application: what it grants, its keys, and its last
// thirty days of requests and cost by route.
export function AppDetail() {
  const { t } = useTranslation();
  const { id } = page.useParams();
  const navigate = useNavigate();
  const apps = useQuery(appsQuery);
  const providers = useQuery(providersQuery);
  const members = useQuery(membersQuery);
  const keys = useQuery(keysQuery());
  const [editing, setEditing] = useState(false);
  const from = fromOf(span);
  const to = utcDay(0);
  const range = { from, to: dayAfter(to), application: id };
  const daily = useQuery(usageQuery({ ...range, by: "day" }));
  const routes = useQuery(usageQuery({ ...range, by: "route" }));
  const toggle = useMutation({ mutationFn: (disabled: boolean) => api.patch(`/weir/v1/admin/apps/${enc(id)}`, { disabled }) });
  const a = apps.data?.find((x) => x.id === id);
  if (apps.isPending) return <Skeleton className="h-40 w-full" />;
  if (!a) return <ErrorAlert error={t("applications.notFound")} />;

  const providerNames = new Map((providers.data ?? []).map((p) => [p.id, p.name]));
  const grantedProviders = (a.allowed_providers ?? ["*"]).includes("*") ? [t("applications.all")] : (a.allowed_providers ?? []).map((p) => providerNames.get(p) ?? p);
  const own = (keys.data ?? []).filter((k) => k.application_id === id && !k.revoked_at);
  const memberName = (m: string) => members.data?.find((x) => x.id === m)?.name ?? m.slice(0, 8);
  const rows = new Map((daily.data?.rows ?? []).map((r) => [r.group, r]));
  const series: Row[] = days(from, to).map((x) => ({ x, requests: rows.get(x)?.requests ?? 0 }));
  const total = daily.data?.total_requests ?? 0;
  const errors = (daily.data?.rows ?? []).reduce((n, r) => n + r.errors, 0);

  return (
    <>
      <PageHeader
        title={a.name}
        description={a.disabled ? <Badge variant="destructive">{t("members.disabled")}</Badge> : t("applications.detailNote", { count: own.length })}
        actions={
          <>
            <Button variant="outline" nativeButton={false} render={<Link to="/usage" search={{ application: id, by: "model" }} />}>
              <ChartColumn />
              {t("members.viewUsage")}
            </Button>
            <Button variant="outline" onClick={() => setEditing(true)}>
              <Pencil />
              {t("common.edit")}
            </Button>
            {id !== defaultApp && (
              <RowMenu
                name={a.name}
                actions={[{ label: a.disabled ? t("common.enable") : t("common.disable"), icon: <Power />, disabled: toggle.isPending, onSelect: () => toggle.mutate(!a.disabled) }]}
                danger={{
                  label: t("common.delete"),
                  icon: <Trash2 />,
                  confirm: t("applications.deleteConfirm", { name: a.name }),
                  onSelect: async () => {
                    await api.del(`/weir/v1/admin/apps/${enc(id)}`);
                    await navigate({ to: "/applications" });
                  },
                }}
                size="default"
              />
            )}
          </>
        }
      />
      <Figures className="mb-6 lg:grid-cols-3">
        <Figure icon={Activity} loading={daily.isPending} label={t("common.requests")} value={count(total)} sub={t("range.last", { count: span })} />
        <Figure icon={CircleDollarSign} loading={daily.isPending} label={t("common.cost")} value={money(daily.data?.total_cost ?? "0")} />
        <Figure icon={TriangleAlert} loading={daily.isPending} label={t("traffic.failed")} value={percent(errors, total)} tone={total > 0 && errors / total >= 0.05 ? "alert" : undefined} />
      </Figures>
      <div className="grid gap-6 lg:grid-cols-12">
        <Section className="lg:col-span-7" title={t("overview.requestsPerDay")}>
          <TimeChart data={series} loading={daily.isPending} kind="bar" series={[{ key: "requests", label: t("common.requests"), color: "var(--flow)" }]} format={(v) => count(v)} height={chartHeight} empty={t("overview.noRequests")} />
        </Section>
        <Section className="lg:col-span-5" title={t("applications.costByRoute")}>
          <BarList items={(routes.data?.rows ?? []).map((r) => ({ key: r.group, label: r.group || "—", value: Number(r.cost) }))} format={(v) => money(v)} empty={t("overview.noPriced")} />
        </Section>
        <Section className="lg:col-span-7" flush title={t("nav.pages.keys")} action={<Button size="sm" variant="outline" nativeButton={false} render={<Link to="/keys" search={{ create: 1 }} />}><KeyRound />{t("keys.create")}</Button>}>
          {own.length === 0 ? (
            <p className="px-6 pb-6 text-sm text-muted-foreground">{t("applications.noKeys")}</p>
          ) : (
            <ul className="divide-y border-t">
              {own.map((k) => (
                <li key={k.id} className="flex items-center justify-between gap-3 px-6 py-3 text-sm">
                  <span className="flex items-center gap-2">
                    <span className="font-medium">{k.name || k.id}</span>
                    {k.disabled && <Badge variant="destructive">{t("keys.disabled")}</Badge>}
                  </span>
                  <Link to="/keys" search={{ member: k.member_id }} className="text-muted-foreground hover:text-foreground hover:underline">
                    {memberName(k.member_id)}
                  </Link>
                </li>
              ))}
            </ul>
          )}
        </Section>
        <Section className="self-start lg:col-span-5" title={t("applications.grants")}>
          <dl className="grid grid-cols-[minmax(0,6rem)_1fr] gap-x-4 gap-y-3 text-sm">
            <dt className="text-muted-foreground">{t("applications.models")}</dt>
            <dd className="flex flex-wrap gap-1.5">{a.allowed.length ? a.allowed.map((m) => <Badge key={m} variant="outline">{m === "*" ? t("applications.all") : m}</Badge>) : t("common.none")}</dd>
            <dt className="text-muted-foreground">{t("nav.pages.providers")}</dt>
            <dd className="flex flex-wrap gap-1.5">{grantedProviders.length ? grantedProviders.map((p) => <Badge key={p} variant="outline">{p}</Badge>) : t("common.none")}</dd>
            <dt className="text-muted-foreground">{t("common.concurrency")}</dt>
            <dd>{a.max_concurrency || t("common.unlimited")}</dd>
            <dt className="text-muted-foreground">{t("safety.policy")}</dt>
            <dd>
              <PolicyName id={a.safety_policy} />
            </dd>
            {a.ward_app_id && (
              <>
                <dt className="text-muted-foreground">{t("applications.wardApp")}</dt>
                <dd className="font-mono text-xs leading-5 break-all">{a.ward_app_id}</dd>
              </>
            )}
          </dl>
        </Section>
      </div>
      <AppEditor editing={editing ? a : null} onClose={() => setEditing(false)} />
    </>
  );
}
