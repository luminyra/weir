import { cn } from "cn";
import type { ReactNode } from "react";

import { Sparkline } from "@luminyra/console/charts/sparkline";

export { StatusPill, TitleCell, type Tone } from "@luminyra/console/cells";

// MeterCell is a part of a whole as a bar with its numbers under it: the
// bar turns to warning at 80% and to the alert at 100%.
export function MeterCell({ value, max, label, sub, className }: { value: number; max: number; label: ReactNode; sub?: ReactNode; className?: string }) {
  const share = max > 0 ? Math.min(1, value / max) : 0;
  const tone = share >= 1 ? "bg-destructive" : share >= 0.8 ? "bg-warning" : "bg-flow";
  return (
    <div className={cn("flex min-w-32 flex-col gap-1", className)}>
      <div className="flex items-baseline justify-between gap-2 text-xs">
        <span className="truncate tabular-nums">{label}</span>
        <span className="shrink-0 text-muted-foreground tabular-nums">{Math.round(share * 100)}%</span>
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-muted">
        <div className={cn("h-full w-(--share) rounded-full transition-[width]", tone)} style={{ "--share": `${share * 100}%` } as React.CSSProperties} />
      </div>
      {sub && <span className="truncate text-[11px] text-muted-foreground">{sub}</span>}
    </div>
  );
}

// TrendCell is a value with its trend over days beside it.
export function TrendCell({ value, daily, bad }: { value: ReactNode; daily: number[]; bad?: boolean }) {
  return (
    <span className="inline-flex items-center justify-end gap-3">
      {daily.some(Boolean) && (
        <span className="max-md:hidden @max-3xl/table:hidden">
          <Sparkline values={daily} color={bad ? "var(--destructive)" : undefined} height={22} className="w-18" />
        </span>
      )}
      <span className="tabular-nums">{value}</span>
    </span>
  );
}
