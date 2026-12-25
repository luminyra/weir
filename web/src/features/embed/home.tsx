import { HomeBody } from "@luminyra/console/embed";
import { moreLink } from "@luminyra/console/overview";
import { ListItem } from "@luminyra/console/section";
import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import { useSubjectName } from "@/features/me/subject";
import { NeedRow, Unread, useNeeds, useTightBudgets } from "@/features/overview/todos";
import type { Summary } from "@/lib/api";
import { count, dayAfter, money, percent, utcDay } from "@/lib/format";
import { myBudgetsQuery, usageQuery } from "@/lib/queries";
import { fromOf } from "@/lib/range";
import { sums } from "@/lib/series";

const days = 7;
// As many rows show, and the overview has the rest.
const most = 3;

const lately = () => ({ from: fromOf(days), to: dayAfter(utcDay(0)), by: "day" });

// Home is weir on the first page of a unified console: the last days' requests,
// cost and failures, and what needs doing. A member who is no admin has their
// own of each, as on their account's page.
export function Home() {
  return useSession().admin ? <Gateway /> : <Own />;
}

function Gateway() {
  const { t } = useTranslation();
  const usage = useQuery(usageQuery(lately()));
  const { items, sources } = useNeeds(false);
  const failed = sources.filter(([, q]) => q.error);
  const rest = items.length - most;
  return (
    <Card span={t("embedded.span", { count: days })} usage={usage} loading={sources.some(([, q]) => q.isPending)} count={failed.length + items.length} done={t("embedded.done")}>
      {failed.map(([name, q]) => (
        <Unread key={name} name={name} query={q} />
      ))}
      {items.slice(0, most).map((need) => (
        <NeedRow key={need.key} need={need} />
      ))}
      {rest > 0 && (
        <ListItem className="text-muted-foreground">
          {t("embedded.more", { count: rest })}
          <Link to="/" className={moreLink}>{t("embedded.seeAll")}</Link>
        </ListItem>
      )}
    </Card>
  );
}

function Own() {
  const { t } = useTranslation();
  const usage = useQuery(usageQuery(lately(), "/weir/v1/me/usage"));
  const budgets = useQuery(myBudgetsQuery);
  const nameOf = useSubjectName();
  const items = useTightBudgets()(budgets.data ?? [], nameOf, <Link to="/me" className={moreLink}>{t("overview.fix.budget")}</Link>);
  return (
    <Card span={t("embedded.own", { count: days })} usage={usage} loading={budgets.isPending} count={budgets.error ? 1 : items.length} done={t("embedded.ownDone")}>
      {budgets.error && <Unread name={t("nav.pages.budgets")} query={budgets} />}
      {items.map((need) => (
        <NeedRow key={need.key} need={need} />
      ))}
    </Card>
  );
}

function Card({ span, usage, loading, count: needs, done, children }: { span: string; usage: UseQueryResult<Summary>; loading: boolean; count: number; done: string; children: ReactNode }) {
  const { t } = useTranslation();
  const s = sums(usage.data?.rows ?? []);
  return (
    <>
      <p className="truncate border-b bg-muted/40 px-4 py-2 text-xs text-muted-foreground sm:px-5">{span}</p>
      <HomeBody
        loading={!usage.data || loading}
        error={usage.data ? null : usage.error}
        figures={[
          { label: t("common.requests"), value: count(s.requests) },
          { label: t("common.cost"), value: money(s.cost) },
          { label: t("overview.failedFigure"), value: percent(s.errors, s.requests), tone: s.requests && s.errors / s.requests >= 0.05 ? "bad" : undefined },
        ]}
        count={needs}
        done={done}
      >
        {children}
      </HomeBody>
    </>
  );
}
