import { useTranslation } from "react-i18next";

import { Meter, MeterLabel } from "@/components/ui/meter";
import type { Limit } from "@/lib/api";
import { money } from "@/lib/format";

// The windows a budget's limit renews over; any other duration, such as
// 12h, is a rolling window of that length.
export const windows = ["day", "week", "month", "5h", "24h"] as const;

export type Window = (typeof windows)[number];

export const isWindow = (w: string): w is Window => (windows as readonly string[]).includes(w);

// useWindowName names a limit's window.
export function useWindowName() {
  const { t } = useTranslation();
  return (w: string) => (isWindow(w) ? t(`budgets.windows.${w}`) : w);
}

// spentOf is what a limit has used: its settled spend and the cost of
// requests still running.
export const spentOf = (l: Limit) => Number(l.spent ?? 0) + Number(l.reserved ?? 0);

// LimitMeter shows how much of a budget's limit is spent.
export function LimitMeter({ limit: l, label }: { limit: Limit; label: string }) {
  const { t } = useTranslation();
  return (
    <Meter value={spentOf(l)} max={Number(l.max)}>
      <MeterLabel className="flex-wrap gap-x-3 gap-y-0.5">
        <span className="min-w-0 truncate">{label}</span>
        <span className="ml-auto text-right">
          {money(l.spent)} / {money(l.max)}
          {Number(l.reserved) > 0 && <span className="text-muted-foreground"> · +{money(l.reserved)} {t("budgets.reserved")}</span>}
        </span>
      </MeterLabel>
    </Meter>
  );
}
