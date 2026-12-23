import { moreLink, Todo, Todos } from "@luminyra/console/overview";
import { ListItem } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Spinner } from "@luminyra/console/ui/spinner";
import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { PiggyBank, Power, Server, TriangleAlert, WalletCards } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";

import { useWindowName } from "@/features/budgets/limits";
import type { Quota } from "@/lib/api";
import { money, percent, relative } from "@/lib/format";
import { budgetsQuery, providersQuery, quotasQuery, statusQuery } from "@/lib/queries";

// A budget is nearly spent at this share, and an allowance at the next.
const tightBudget = 0.7;
const lowQuota = 0.8;
// As many rows show before the rest is asked for.
const first = 6;

interface Item {
  key: string;
  icon: ReactNode;
  tone: "warn" | "bad";
  title: string;
  note: ReactNode;
  action?: ReactNode;
}

// Pending is what needs doing about the gateway: what its service complains
// of, providers and credentials that are off, and budgets and allowances that
// run out. Each is read by itself: one that is slow or cannot be read says so
// in a row of its own and holds none of the others up.
export function Pending() {
  const { t } = useTranslation();
  const windowName = useWindowName();
  const [all, setAll] = useState(false);
  const status = useQuery(statusQuery);
  const providers = useQuery(providersQuery);
  const budgets = useQuery(budgetsQuery);
  const quotas = useQuery(quotasQuery);

  const provider = (name?: string) =>
    name && (
      <Link to="/providers/$name" params={{ name }} className={moreLink}>
        {t("overview.fix.provider")}
      </Link>
    );
  const items: Item[] = [
    ...(status.data?.problems ?? []).map((p): Item => {
      // "route x: what is wrong": the subject, then why.
      const [what, ...why] = p.split(": ");
      return { key: p, icon: <TriangleAlert />, tone: "bad", title: why.length ? what : t("overview.problem"), note: why.length ? why.join(": ") : p };
    }),
    ...(providers.data ?? []).flatMap((p) => {
      const off = (id: string, title: string, reason?: string, by?: string): Item => ({
        key: id,
        icon: <Power />,
        tone: "bad",
        title,
        note: [by && t(by === "auto" ? "overview.offByWeir" : "overview.offByAdmin"), reason].filter(Boolean).join(t("overview.because")) || t("common.off"),
        action: provider(p.name),
      });
      return [
        ...(p.disabled ? [off(p.id, t("overview.isOff", { name: p.name }), p.disabled_reason, p.disabled_by)] : []),
        ...(p.credentials ?? []).filter((c) => c.disabled).map((c) => off(c.id, t("overview.isOff", { name: `${p.name} / ${c.label}` }), c.disabled_reason, c.disabled_by)),
      ];
    }),
    ...(budgets.data ?? [])
      .flatMap((b) => b.limits.map((l) => ({ b, l, used: Number(l.spent ?? 0) + Number(l.reserved ?? 0), max: Number(l.max) })))
      .filter((x) => x.max > 0 && x.used / x.max >= tightBudget)
      .sort((a, b) => b.used / b.max - a.used / a.max)
      .map(({ b, l, used, max }): Item => ({
        key: b.subject + l.window,
        icon: <PiggyBank />,
        tone: used >= max ? "bad" : "warn",
        title: t("overview.budgetUsed", { name: b.name ?? b.subject, share: percent(used, max) }),
        note: t("overview.budgetNote", { window: windowName(l.window), used: money(used), max: money(max) }),
        action: (
          <Link to="/budgets" className={moreLink}>
            {t("overview.fix.budget")}
          </Link>
        ),
      })),
    ...(quotas.data ?? []).flatMap((q, i) => {
      const item = quota(q);
      return item ? [{ key: q.credential_id ?? `quota-${i}`, icon: <WalletCards />, action: provider(q.provider), ...item }] : [];
    }),
  ].sort((a, b) => Number(b.tone === "bad") - Number(a.tone === "bad"));

  // quota is what is wrong with an allowance, if anything is.
  function quota(q: Quota): Pick<Item, "tone" | "title" | "note"> | undefined {
    const name = [q.provider, q.credential].filter(Boolean).join(" / ");
    if (q.error) return { tone: "warn", title: t("overview.quotaUnread", { name }), note: q.error };
    const fullest = (q.windows ?? []).filter((w) => w.limit > 0).sort((a, b) => b.used / b.limit - a.used / a.limit)[0];
    const resets = fullest?.resets_at ? t("overview.quotaResets", { when: relative(fullest.resets_at) }) : "";
    if (q.exhausted) return { tone: "bad", title: t("overview.quotaSpent", { name }), note: [fullest?.name, resets].filter(Boolean).join(" · ") || t("overview.quotaSpentNote") };
    if (!fullest || fullest.used / fullest.limit < lowQuota) return undefined;
    return { tone: "warn", title: t("overview.quotaUsed", { name, share: percent(fullest.used, fullest.limit) }), note: [fullest.name, resets].filter(Boolean).join(" · ") };
  }

  const sources: [name: string, query: UseQueryResult<unknown>][] = [
    [t("overview.source.status"), status],
    [t("nav.pages.providers"), providers],
    [t("nav.pages.budgets"), budgets],
    [t("overview.source.quotas"), quotas],
  ];
  const failed = sources.filter(([, q]) => q.error);
  const waiting = sources.filter(([, q]) => q.isPending);
  const loading = waiting.length === sources.length;
  const shown = all ? items : items.slice(0, first);
  return (
    <Todos title={t("overview.todo")} count={loading ? 0 : items.length + failed.length + waiting.length} done={t("overview.todoNone")} loading={loading}>
      {failed.map(([name, q]) => (
        <Todo
          key={name}
          icon={<Server />}
          tone="bad"
          title={t("overview.unread", { name })}
          action={
            <Button size="sm" variant="outline" disabled={q.isFetching} onClick={() => void q.refetch()} aria-label={t("overview.retryOf", { name })}>
              {t("overview.retry")}
            </Button>
          }
        >
          {q.error?.message}
        </Todo>
      ))}
      {shown.map(({ key, note, ...rest }) => (
        <Todo key={key} {...rest}>
          <span className="line-clamp-2 [overflow-wrap:anywhere]">{note}</span>
        </Todo>
      ))}
      {items.length > shown.length && (
        <ListItem>
          <Button size="sm" variant="ghost" className="-ml-2.5 text-link" onClick={() => setAll(true)}>
            {t("overview.showAll", { count: items.length })}
          </Button>
        </ListItem>
      )}
      {waiting.length > 0 && (
        <ListItem className="justify-start text-muted-foreground">
          <Spinner className="size-4" />
          {t("overview.reading", { names: waiting.map(([name]) => name).join(t("overview.and")) })}
        </ListItem>
      )}
    </Todos>
  );
}
