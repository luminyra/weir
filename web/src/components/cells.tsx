import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { cn } from "cn";

import { Sparkline } from "@/components/charts/sparkline";

// Table cells richer than text, the same on every list: a status pill, a
// meter, a trend and a titled cell. Text stays in the text inks; color
// marks state and nothing else.

export type Tone = "ok" | "warn" | "bad" | "off" | "info";

const tones: Record<Tone, string> = { ok: "pill-ok", warn: "pill-warn", bad: "pill-bad", off: "pill-off", info: "pill-info" };

// StatusPill is a state with a dot and a word, never color alone.
export function StatusPill({ tone, children }: { tone: Tone; children: ReactNode }) {
  return <span className={cn("pill", tones[tone])}>{children}</span>;
}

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
          <Sparkline values={daily} stroke={bad ? "var(--destructive)" : "var(--flow)"} width={72} height={22} />
        </span>
      )}
      <span className="tabular-nums">{value}</span>
    </span>
  );
}

// TitleCell is a row's name: an icon or mark in a tile, the name and a
// quieter line under it.
export function TitleCell({ mark, icon: Icon, title, sub }: { mark?: ReactNode; icon?: LucideIcon; title: ReactNode; sub?: ReactNode }) {
  return (
    <span className="flex min-w-0 items-center gap-3">
      {mark ?? (Icon && (
        <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-muted text-muted-foreground" aria-hidden="true">
          <Icon className="size-4" />
        </span>
      ))}
      <span className="flex min-w-0 flex-col leading-tight">
        <span className="truncate font-medium">{title}</span>
        {sub && <span className="truncate text-xs text-muted-foreground">{sub}</span>}
      </span>
    </span>
  );
}
