import { AppMark } from "@luminyra/console/app-mark";
import { DetailError, DetailHeader, DetailHeaderSkeleton } from "@luminyra/console/detail-header";
import { RowMenu } from "@luminyra/console/row-menu";
import { Figure, Figures, Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { ChartColumn, KeyRound, Pencil, Power, Trash2 } from "lucide-react";
import { Activity, CircleDollarSign, TriangleAlert } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";

import { BarList } from "@luminyra/console/charts/bar-list";
import { chartHeight } from "@/components/charts/height";
import { type Row, TimeChart } from "@luminyra/console/charts/time-chart";
import { PolicyName } from "@/components/policy-select";
import { api, enc } from "@/lib/api";
import { useAppMark } from "@/lib/app-mark";
import { count, dayAfter, days, money, percent, utcDay } from "@/lib/format";
import { appsQuery, keysQuery, membersQuery, providersQuery, usageQuery } from "@/lib/queries";
import { fromOf } from "@/lib/range";

import { AppEditor } from "./app-editor";
import { defaultApp } from "./index";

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
  const { at, mark } = useAppMark();
  if (apps.isPending) return <DetailHeaderSkeleton />;
  if (!a) return <DetailError name={t("common.application")} error={apps.error ?? t("applications.notFound")} />;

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
      <DetailHeader
        name={a.name}
        avatar={<AppMark {...mark(a)} size="lg" beside className="font-medium" />}
        status={a.disabled && <Badge variant="destructive">{t("members.disabled")}</Badge>}
        description={!a.disabled && t("applications.detailNote", { count: own.length })}
        label={t("applications.grants")}
        facts={[
          [t("applications.models"), <Badges key="models" items={a.allowed.map((m) => (m === "*" ? t("applications.all") : m))} />],
          [t("nav.pages.providers"), <Badges key="providers" items={grantedProviders} />],
          [t("common.concurrency"), a.max_concurrency || t("common.unlimited")],
          [t("safety.policy"), <PolicyName key="policy" id={a.safety_policy} />],
          ...(a.durable_usage ? [[t("applications.usage"), t("applications.durable")] as [string, ReactNode]] : []),
          ...(a.ward_app_id ? [[t("applications.wardApp"), <span key="ward" className="flex flex-col">{at(id)?.name}<span className="font-mono text-xs leading-5 font-normal break-all">{a.ward_app_id}</span></span>] as [string, ReactNode]] : []),
        ]}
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
      <Figures columns={3} className="mb-5">
        <Figure icon={Activity} loading={daily.isPending} label={t("common.requests")} value={count(total)} sub={t("range.last", { count: span })} />
        <Figure icon={CircleDollarSign} loading={daily.isPending} label={t("common.cost")} value={money(daily.data?.total_cost ?? "0")} />
        <Figure icon={TriangleAlert} loading={daily.isPending} label={t("traffic.failed")} value={percent(errors, total)} tone={total > 0 && errors / total >= 0.05 ? "alert" : undefined} />
      </Figures>
      <div className="grid gap-5 lg:grid-cols-12">
        <Section className="lg:col-span-7" title={t("overview.requestsPerDay")}>
          <TimeChart data={series} loading={daily.isPending} kind="bar" series={[{ key: "requests", label: t("common.requests"), color: "var(--chart-solo)" }]} format={(v) => count(v)} height={chartHeight} empty={t("overview.noRequests")} />
        </Section>
        <Section className="lg:col-span-5" title={t("applications.costByRoute")}>
          <BarList label={t("applications.costByRoute")} items={(routes.data?.rows ?? []).map((r) => ({ key: r.group, name: r.group || "—", label: r.group || "—", value: Number(r.cost) }))} format={(v) => money(v)} empty={t("overview.noPriced")} />
        </Section>
        <Section className="lg:col-span-12" flush title={t("nav.pages.keys")} action={<Button size="sm" variant="outline" nativeButton={false} render={<Link to="/keys" search={{ create: 1 }} />}><KeyRound />{t("keys.create")}</Button>}>
          {own.length === 0 ? (
            <p className="px-4 py-4 text-sm sm:px-5 text-muted-foreground">{t("applications.noKeys")}</p>
          ) : (
            <ul className="divide-y">
              {own.map((k) => (
                <li key={k.id} className="flex items-center justify-between gap-3 px-4 py-3 sm:px-5 text-sm">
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
      </div>
      <AppEditor editing={editing ? a : null} onClose={() => setEditing(false)} />
    </>
  );
}

// Badges names what an application may use, or says there is nothing.
function Badges({ items }: { items: string[] }) {
  const { t } = useTranslation();
  if (items.length === 0) return t("common.none");
  return (
    <span className="flex flex-wrap gap-1.5">
      {items.map((i) => (
        <Badge key={i} variant="outline">{i}</Badge>
      ))}
    </span>
  );
}
