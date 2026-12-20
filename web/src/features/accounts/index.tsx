import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Ban, CircleDollarSign, Gauge, KeyRound, RefreshCw, Wallet } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { PresetMark } from "@/components/brand";
import { MeterCell, StatusPill, TitleCell, TrendCell } from "@/components/cells";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { PageHeader } from "@/components/page-header";
import { Figure, Figures, Section } from "@/components/section";
import { Segmented } from "@/components/segmented";
import { Button } from "@/components/ui/button";
import { useWindowName } from "@/features/budgets/limits";
import { signsIn } from "@/features/providers/sign-in";
import { api, type Credential, enc, type Provider, type Quota, type QuotaWindow } from "@/lib/api";
import { count, dayAfter, days, money, relative, utcDay } from "@/lib/format";
import { qk } from "@/lib/query-keys";
import { providersQuery, usageQuery } from "@/lib/queries";
import { fromOf } from "@/lib/range";

// An Account is one credential of one provider: an API key, a relay's
// key or a subscription, with what it used and has left. A subscription
// is one signed in through the browser, or one whose vendor reports
// allowance windows, such as a coding plan's five hours and week.
interface Account {
  id: string;
  provider: Provider;
  cred: Credential;
  subscription: boolean;
  requests: number;
  errors: number;
  cost: number;
  daily: number[];
  quota?: Quota;
  // tightest is the fullest allowance window, the one that runs out first.
  tightest?: QuotaWindow;
  // left is the share of the tightest limit left, of the allowance or the
  // spend cap, 0..1; undefined when the account has neither.
  left?: number;
  state: "ok" | "low" | "out" | "capped" | "off" | "proxy" | "error";
}

const fill = (w: QuotaWindow) => (w.limit > 0 ? w.used / w.limit : 0);

// Accounts lists every upstream account, a provider's credentials and
// signed-in subscriptions, with its use in the range, the allowance its
// vendor reports and its spend cap: which runs out first.
export function Accounts() {
  const { t } = useTranslation();
  const windowName = useWindowName();
  const [span, setSpan] = useState<"7" | "30">("7");
  const [kind, setKind] = useState<"all" | "subscription" | "key">("all");
  const providers = useQuery(providersQuery);
  const quotas = useQuery({ queryKey: qk.quota(), queryFn: () => api.get<{ quotas: Quota[] }>("/weir/v1/admin/quota").then((r) => r.quotas ?? []) });
  const from = fromOf(Number(span));
  const to = utcDay(0);
  const usage = useQuery(usageQuery({ from, to: dayAfter(to), by: "credential", split: "day" }));
  const xs = days(from, to);

  const accounts = useMemo<Account[]>(() => {
    const rows = usage.data?.rows ?? [];
    const byQuota = new Map((quotas.data ?? []).map((q) => [q.credential_id ?? `${q.provider}/${q.credential}`, q]));
    return (providers.data ?? []).flatMap((p) =>
      (p.credentials ?? []).map((c) => {
        const group = `${p.name}/${c.label}`;
        const mine = rows.filter((r) => r.group === group);
        const perDay = new Map(mine.map((r) => [r.split ?? "", r.requests]));
        const quota = byQuota.get(c.id) ?? byQuota.get(group);
        const windows = (quota?.windows ?? []).filter((w) => w.limit > 0);
        const tightest = windows.length ? windows.reduce((a, b) => (fill(b) > fill(a) ? b : a)) : undefined;
        const capLeft = c.spend_cap ? 1 - Math.min(1, Number(c.spent ?? 0) / Number(c.spend_cap.amount)) : undefined;
        const quotaLeft = tightest ? 1 - Math.min(1, fill(tightest)) : undefined;
        const left = [capLeft, quotaLeft].filter((x): x is number => x !== undefined).reduce<number | undefined>((a, b) => (a === undefined ? b : Math.min(a, b)), undefined);
        const state: Account["state"] = c.disabled || p.disabled ? "off" : p.proxy_down ? "proxy" : c.capped_until ? "capped" : quota?.exhausted ? "out" : quota?.error ? "error" : left !== undefined && left < 0.2 ? "low" : "ok";
        return {
          id: c.id, provider: p, cred: c, subscription: signsIn(p.preset) || windows.length > 0,
          requests: mine.reduce((n, r) => n + r.requests, 0), errors: mine.reduce((n, r) => n + r.errors, 0), cost: mine.reduce((n, r) => n + Number(r.cost), 0),
          daily: xs.map((x) => perDay.get(x) ?? 0), quota, tightest, left, state,
        };
      }),
    );
  }, [providers.data, quotas.data, usage.data, xs]);

  const shown = accounts.filter((a) => kind === "all" || (kind === "subscription") === a.subscription);
  const order = { proxy: 0, out: 1, capped: 2, low: 3, error: 4, ok: 5, off: 6 };
  shown.sort((a, b) => order[a.state] - order[b.state] || (a.left ?? 2) - (b.left ?? 2) || b.cost - a.cost);
  const windowLabel = (n: string) => (n === "5h" ? t("accounts.fiveHours") : windowName(n));
  const stateText = (s: Account["state"]) => t(`accounts.states.${s}`);
  const toneOf = (s: Account["state"]) => ({ ok: "ok", low: "warn", out: "bad", capped: "bad", proxy: "bad", error: "warn", off: "off" } as const)[s];

  const col = columns<Account>();
  const cols = col.columns([
    col.accessor((a) => `${a.provider.name} ${a.cred.label}`, {
      id: "account",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("accounts.account")} />,
      cell: ({ row: { original: a } }) => (
        <Link to="/providers/$name" params={{ name: a.provider.name }} className="group/brand block outline-ring focus-visible:outline-2">
          <TitleCell mark={<PresetMark preset={a.provider.preset} size="sm" tile />} title={a.cred.label} sub={`${a.provider.name}${a.subscription ? ` · ${t("accounts.subscription")}` : ""}`} />
        </Link>
      ),
    }),
    col.accessor("state", { header: t("common.state"), cell: ({ row: { original: a } }) => <StatusPill tone={toneOf(a.state)} pulse={a.state === "out" || a.state === "capped" || a.state === "proxy"}>{stateText(a.state)}</StatusPill> }),
    col.accessor("requests", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.requests")} />,
      meta: { align: "right" },
      cell: ({ row: { original: a } }) => <TrendCell value={count(a.requests)} daily={a.daily} bad={a.requests > 0 && a.errors / a.requests >= 0.05} />,
    }),
    col.accessor("cost", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.cost")} />, meta: { align: "right" }, cell: ({ getValue }) => <span className="tabular-nums">{money(getValue())}</span> }),
    col.accessor((a) => a.left ?? 2, {
      id: "allowance",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("accounts.allowanceUsed")} />,
      meta: { className: "min-w-44", wide: true },
      cell: ({ row: { original: a } }) =>
        a.tightest ? (
          <MeterCell value={a.tightest.used} max={a.tightest.limit} label={a.tightest.unit === "%" ? t("accounts.usedPercent", { window: windowLabel(a.tightest.name), used: Math.round(a.tightest.used) }) : t("accounts.usedOf", { window: windowLabel(a.tightest.name), used: count(a.tightest.used), limit: count(a.tightest.limit) })} sub={a.tightest.resets_at ? t("accounts.renews", { when: relative(a.tightest.resets_at) }) : undefined} />
        ) : a.quota?.balance !== undefined ? (
          <span className="flex items-center gap-1.5 tabular-nums"><Wallet className="size-3.5 text-muted-foreground" />{t("accounts.balance", { value: `${a.quota.balance.toLocaleString()} ${a.quota.currency ?? ""}`.trim() })}</span>
        ) : a.quota?.error ? (
          <span className="line-clamp-1 text-xs text-destructive" title={a.quota.error}>{t("accounts.readFailed")}</span>
        ) : (
          <span className="text-xs text-muted-foreground">{t("accounts.noAllowance")}</span>
        ),
    }),
    col.display({
      id: "cap",
      header: t("accounts.spendCap"),
      meta: { className: "min-w-40 max-lg:hidden", wide: true },
      cell: ({ row: { original: a } }) =>
        a.cred.spend_cap ? (
          <MeterCell value={Number(a.cred.spent ?? 0)} max={Number(a.cred.spend_cap.amount)} label={`${money(a.cred.spent ?? "0")} / ${money(a.cred.spend_cap.amount)}`} sub={a.cred.capped_until ? t("accounts.resumes", { when: relative(a.cred.capped_until) }) : windowName(a.cred.spend_cap.window)} />
        ) : (
          <span className="text-xs text-muted-foreground">{t("common.unlimited")}</span>
        ),
    }),
  ]);

  const total = accounts.length;
  const subs = accounts.filter((a) => a.subscription).length;
  const tight = accounts.filter((a) => a.state === "low" || a.state === "out" || a.state === "capped").length;
  const spend = accounts.reduce((s, a) => s + a.cost, 0);
  return (
    <>
      <PageHeader title={t("nav.pages.accounts")} description={t("accounts.description")} actions={<Button variant="outline" disabled={quotas.isFetching} onClick={() => void Promise.allSettled([...new Set((quotas.data ?? []).map((q) => q.provider).filter(Boolean))].map((name) => api.post(`/weir/v1/admin/providers/${enc(name!)}/quota/refresh`))).then(() => quotas.refetch())}><RefreshCw className={quotas.isFetching ? "animate-spin" : undefined} />{t("accounts.readNow")}</Button>} />
      <ErrorAlert error={providers.error ?? quotas.error ?? usage.error} className="mb-4" />
      <Figures className="mb-6">
        <Figure icon={KeyRound} loading={providers.isPending} label={t("accounts.count")} value={count(total)} sub={t("accounts.subscriptions", { count: subs })} />
        <Figure icon={Gauge} loading={quotas.isPending} label={t("accounts.running")} value={count(tight)} tone={tight > 0 ? "alert" : undefined} sub={t("accounts.runningNote")} />
        <Figure icon={CircleDollarSign} loading={usage.isPending} label={t("common.cost")} value={money(spend)} sub={t("accounts.inDays", { count: Number(span) })} />
        <Figure icon={Ban} label={t("accounts.off")} value={count(accounts.filter((a) => a.state === "off").length)} sub={t("accounts.offNote")} />
      </Figures>
      <Section
        flush
        title={t("accounts.all")}
        description={t("accounts.allNote")}
        action={
          <div className="flex flex-wrap gap-2">
            <Segmented label={t("accounts.kind")} value={kind} onChange={setKind} items={[{ value: "all", label: t("accounts.kinds.all") }, { value: "subscription", label: t("accounts.kinds.subscription") }, { value: "key", label: t("accounts.kinds.key") }]} />
            <Segmented label={t("range.label")} value={span} onChange={setSpan} items={[{ value: "7", label: t("range.short", { count: 7 }) }, { value: "30", label: t("range.short", { count: 30 }) }]} />
          </div>
        }
      >
        <DataTable columns={cols} rowId={(a) => a.id} data={shown} loading={providers.isPending} search={t("common.search")} empty={t("accounts.empty")} />
      </Section>
    </>
  );
}
