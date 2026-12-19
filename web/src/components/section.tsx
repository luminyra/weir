import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { cn } from "cn";

import { Skeleton } from "@/components/ui/skeleton";

// Section is a titled part of a page: a heading, an optional note and
// action, and its content. It sits on the page itself, or with card on a
// white card of its own, as TailAdmin's chart panels; charts in it draw
// their gaps in the color behind them.
export function Section({ title, description, action, children, className, id, card }: { title: ReactNode; description?: ReactNode; action?: ReactNode; children: ReactNode; className?: string; id?: string; card?: boolean }) {
  return (
    <section id={id} aria-label={typeof title === "string" ? title : undefined} className={cn("flex min-w-0 flex-col gap-3", card ? "gap-5 rounded-2xl border bg-card p-5 [--chart-surface:var(--card)] sm:p-6" : "[--chart-surface:var(--background)]", className)}>
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end sm:justify-between sm:gap-6">
        <div className="min-w-0">
          <h2 className="text-section">{title}</h2>
          {description && <p className="text-xs text-muted-foreground">{description}</p>}
        </div>
        {action && <div className="shrink-0">{action}</div>}
      </div>
      {children}
    </section>
  );
}

// Figure is a headline number on a card of its own, as TailAdmin's
// metric cards: an icon in a tinted tile, then its name, the number large
// and set in condensed tabular figures, and a line under it. An alert
// tints the tile and the number.
export function Figure({ label, value, sub, tone, loading, icon: Icon }: { label: string; value: ReactNode; sub?: ReactNode; tone?: "alert"; loading?: boolean; icon?: LucideIcon }) {
  return (
    <div className="flex min-w-0 flex-col rounded-2xl border bg-card p-5 md:p-6">
      {Icon && (
        <span className={cn("mb-5 grid size-12 place-items-center rounded-xl", tone === "alert" ? "bg-destructive/10 text-destructive" : "bg-brand-wash text-brand-ink")} aria-hidden="true">
          <Icon className="size-6" />
        </span>
      )}
      <span className="text-sm text-muted-foreground">{label}</span>
      {loading ? <Skeleton className="mt-2 h-9 w-28" /> : <span className={cn("mt-2 text-[1.875rem] leading-[2.375rem] font-bold font-stretch-semi-condensed tabular-nums", tone === "alert" && "text-destructive")}>{value}</span>}
      {sub && <span className="mt-1 truncate text-xs text-muted-foreground tabular-nums">{sub}</span>}
    </div>
  );
}

// Figures sets headline cards side by side, two to a row on a phone and
// four on a wide screen.
export function Figures({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn("grid grid-cols-2 gap-4 md:gap-6 lg:grid-cols-4", className)}>{children}</div>;
}
