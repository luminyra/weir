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
import { readProblem, readRefusal } from "@/lib/problems";

// A budget is nearly spent at this share, and an allowance at the next.
const tightBudget = 0.7;
const lowQuota = 0.8;
// As many rows show before the rest is asked for.
const first = 4;

interface Item {
  key: string;
  icon: ReactNode;
  tone: "warn" | "bad";
  title: string;
  note: ReactNode;
  // raw is the service's or the vendor's own words, kept folded under the note.
  raw?: string;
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
    ...(status.data?.problems ?? []).map((raw): Item => {
      const { known, name = "", target } = readProblem(raw);
      const at = { key: raw, icon: <TriangleAlert />, tone: "bad" as const, raw };
      if (!known) return { ...at, title: t("overview.problem"), note: t("overview.problems.unknown") };
      return {
        ...at,
        title: t(known === "policy" ? "overview.problems.ofPolicy" : known === "provider" || known === "proxy" ? "overview.problems.ofProvider" : "overview.problems.ofRoute", { name }),
        note: t(`overview.problems.${known}`, { target }),
        action:
          known === "policy" ? (
            <Link to="/safety" className={moreLink}>
              {t("overview.fix.policy")}
            </Link>
          ) : known === "provider" || known === "proxy" ? (
            provider(name)
          ) : (
            <Link to="/routes/$name" params={{ name }} className={moreLink}>
              {t("overview.fix.route")}
            </Link>
          ),
      };
    }),
    ...(providers.data ?? []).flatMap((p) => {
      const off = (id: string, title: string, reason?: string, by?: string): Item => ({
        key: id,
        icon: <Power />,
        tone: "bad",
        title,
        // What weir met is in the vendor's words; what an admin wrote is theirs.
        ...(by === "auto" ? { note: t(`overview.refusals.${readRefusal(reason)}`), raw: reason } : { note: [by && t("overview.offByAdmin"), reason].filter(Boolean).join(t("overview.because")) || t("common.off") }),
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
  function quota(q: Quota): Pick<Item, "tone" | "title" | "note" | "raw"> | undefined {
    const name = [q.provider, q.credential].filter(Boolean).join(" / ");
    if (q.error) return { tone: "warn", title: t("overview.quotaUnread", { name }), note: t("overview.quotaUnreadNote"), raw: q.error };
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
      {shown.map(({ key, note, raw, ...rest }) => (
        <Todo key={key} {...rest}>
          <span className="[overflow-wrap:anywhere]">{note}</span>
          {raw && <Raw text={raw} />}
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

// Raw is the original words behind a note, shown when asked for.
function Raw({ text }: { text: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  return (
    <span className="mt-0.5 block">
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)} className="rounded-sm underline underline-offset-2 outline-ring hover:text-foreground focus-visible:outline-2 focus-visible:outline-offset-2">
        {t(open ? "overview.hideRaw" : "overview.showRaw")}
      </button>
      {open && <code className="mt-1 block rounded-md bg-muted px-2 py-1.5 font-mono text-xs [overflow-wrap:anywhere] text-foreground">{text}</code>}
    </span>
  );
}
