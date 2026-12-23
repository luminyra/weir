import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { Sparkline } from "@luminyra/console/charts/sparkline";
import { count, dayAfter, days, money, percent, utcDay } from "@/lib/format";
import { usageQuery } from "@/lib/queries";
import { fromOf } from "@/lib/range";

// The days a detail page's traffic covers.
export const trafficDays = 14;

// useTraffic reads the last two weeks of usage by provider or by route,
// per day; every detail page of that kind shares the one summary.
export function useTraffic(by: "provider" | "route") {
  const from = fromOf(trafficDays);
  const to = utcDay(0);
  const q = useQuery(usageQuery({ from, to: dayAfter(to), by, split: "day" }));
  const xs = days(from, to);
  const of = (name: string) => {
    const rows = (q.data?.rows ?? []).filter((r) => r.group === name);
    const perDay = new Map(rows.map((r) => [r.split ?? "", r.requests]));
    return {
      requests: rows.reduce((n, r) => n + r.requests, 0),
      errors: rows.reduce((n, r) => n + r.errors, 0),
      cost: rows.reduce((n, r) => n + Number(r.cost), 0),
      daily: xs.map((x) => perDay.get(x) ?? 0),
    };
  };
  return { loading: q.isPending, error: q.error, of };
}

// Traffic is a provider's or a route's last two weeks: requests with
// their trend, the share that failed and the cost.
export function Traffic({ by, name }: { by: "provider" | "route"; name: string }) {
  const { t } = useTranslation();
  const traffic = useTraffic(by);
  if (traffic.loading) return <Skeleton className="h-28 w-full" />;
  const x = traffic.of(name);
  const bad = x.requests > 0 && x.errors / x.requests >= 0.05;
  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-end justify-between gap-3">
        <div className="flex flex-col">
          <span className="text-[2rem] leading-none font-medium tracking-tight font-stretch-semi-condensed tabular-nums">{count(x.requests)}</span>
          <span className="text-xs text-muted-foreground">{t("traffic.requests", { count: trafficDays })}</span>
        </div>
        {x.requests > 0 && <Sparkline values={x.daily} height={40} className="w-30" />}
      </div>
      <dl className="grid grid-cols-2 gap-3 text-sm">
        <div>
          <dt className="text-xs text-muted-foreground">{t("traffic.failed")}</dt>
          <dd className={bad ? "font-medium text-destructive tabular-nums" : "tabular-nums"}>{percent(x.errors, x.requests)}</dd>
        </div>
        <div>
          <dt className="text-xs text-muted-foreground">{t("common.cost")}</dt>
          <dd className="tabular-nums">{money(x.cost)}</dd>
        </div>
      </dl>
    </div>
  );
}

// TrafficCell is a table cell's view of the same: the trend, the requests
// and, when at least 5% failed, that share in the alert color.
export function TrafficCell({ requests, errors, daily }: { requests: number; errors: number; daily: number[] }) {
  const bad = requests > 0 && errors / requests >= 0.05;
  return (
    <span className="inline-flex items-center justify-end gap-3">
      {/* The same three slots with no traffic, so the counts line up. */}
      <span className="inline-block w-[72px] max-md:hidden @max-3xl/table:hidden">
        <Sparkline values={daily} color={bad ? "var(--destructive)" : undefined} height={20} />
      </span>
      <span className={requests ? "min-w-12 tabular-nums" : "min-w-12 text-muted-foreground tabular-nums"}>{count(requests)}</span>
      <span className={bad ? "w-10 text-xs font-medium text-destructive tabular-nums" : "w-10 text-xs text-muted-foreground tabular-nums"}>{requests ? percent(errors, requests) : ""}</span>
    </span>
  );
}
