import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { cn } from "cn";

import { Skeleton } from "@/components/ui/skeleton";

// The console's layout rules, so that every page is built of the same
// blocks:
//
//   - a block of content is a Section: a white card, rounded-2xl with a
//     hairline border, a 24px gutter on every side, a title in
//     text-section with an optional note in text-sm under it and an
//     action at its right, and the content 20px under the title;
//   - a Section whose content is a table is flush: the table runs to the
//     card's edges, its first and last columns on the same 24px gutter;
//   - headline numbers are Figures, all the same height;
//   - blocks and the columns of a grid are 24px apart (gap-6), and a
//     chart is 240px tall.
export const chartHeight = 240;

// Section is a block of a page: a card with a title, an optional note and
// action, and its content. Charts in it draw their gaps in the card's
// color.
export function Section({ title, description, action, children, className, id, flush }: { title: ReactNode; description?: ReactNode; action?: ReactNode; children: ReactNode; className?: string; id?: string; flush?: boolean }) {
  return (
    <section id={id} aria-label={typeof title === "string" ? title : undefined} className={cn("flex min-w-0 flex-col overflow-hidden rounded-2xl border bg-card transition-[border-color,box-shadow] duration-300 ease-out-quint [--chart-surface:var(--card)] hover:border-input hover:shadow-[0_8px_24px_-16px_var(--weir-lift)]", className)}>
      <div className="flex flex-col gap-3 px-6 pt-6 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h2 className="text-section">{title}</h2>
          {description && <p className="mt-0.5 text-sm text-muted-foreground">{description}</p>}
        </div>
        {action && <div className="flex shrink-0 flex-wrap items-center gap-2">{action}</div>}
      </div>
      <div className={cn("flex min-w-0 flex-1 flex-col gap-4 pt-5", !flush && "px-6 pb-6")}>{children}</div>
    </section>
  );
}

// Figure is a headline number on a card of its own: its name and an icon
// in a tinted tile on one line, the number under them in condensed
// tabular figures, and a line under it, kept even when empty so that
// every figure is the same height. An alert tints the tile and the
// number.
export function Figure({ label, value, sub, tone, loading, icon: Icon }: { label: string; value: ReactNode; sub?: ReactNode; tone?: "alert"; loading?: boolean; icon?: LucideIcon }) {
  return (
    <div className="group/figure lift flex min-w-0 flex-col rounded-2xl border bg-card p-6">
      <div className="flex items-center justify-between gap-3">
        <span className="truncate text-sm text-muted-foreground">{label}</span>
        {Icon && (
          <span className={cn("grid size-10 shrink-0 place-items-center rounded-xl transition-transform duration-500 ease-spring group-hover/figure:scale-110 group-hover/figure:-rotate-6", tone === "alert" ? "bg-destructive/10 text-destructive" : "bg-brand-wash text-brand-ink")} aria-hidden="true">
            <Icon className="size-5" />
          </span>
        )}
      </div>
      {loading ? <Skeleton className="mt-2 h-9 w-28" /> : <span key={typeof value === "string" || typeof value === "number" ? value : undefined} className={cn("mt-2 animate-[weir-rise_0.5s_var(--ease-out-quint)_both] truncate text-[1.75rem] leading-9 font-bold font-stretch-semi-condensed tabular-nums", tone === "alert" && "text-destructive")}>{value}</span>}
      <span className="mt-1 truncate text-xs text-muted-foreground tabular-nums">{sub ?? "\u00a0"}</span>
    </div>
  );
}

// Figures sets headline cards side by side, two to a row on a phone and
// four on a wide screen, 24px apart.
export function Figures({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn("stagger grid grid-cols-2 gap-4 sm:gap-6 lg:grid-cols-4", className)}>{children}</div>;
}
