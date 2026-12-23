import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";
import { cn } from "cn";

import { Skeleton } from "@/components/ui/skeleton";

// The console's layout rules, so that every page is built of the same
// blocks:
//
//   - the thing a page is about heads it on a ticket (IdTicket); the rest
//     of its blocks are Sections: white cards, rounded-2xl with a
//     hairline border, a 24px gutter on every side, a title in
//     text-section with an optional note in text-sm under it and an
//     action at its right, and the content 20px under the title;
//   - a Section whose content is a table is flush: the table runs to the
//     card's edges, its first and last columns on the same 24px gutter;
//   - headline numbers are Figures, small tickets all the same height;
//   - blocks and the columns of a grid are 24px apart (gap-6), and a
//     chart is 240px tall;
//   - in a row of charts side by side (a .paired grid) each note takes
//     two lines, so the plots start at the same height.
export const chartHeight = 240;

// Aside is something short beside a page's main list, without a frame.
export function Aside({ title, description, children }: { title: string; description?: ReactNode; children: ReactNode }) {
  return (
    <section aria-label={title} className="min-w-0">
      <h2 className="text-section">{title}</h2>
      {description && <p className="mt-0.5 text-sm text-pretty text-muted-foreground">{description}</p>}
      <div className="mt-2">{children}</div>
    </section>
  );
}

// Section is a block of a page: a card with a title, an optional note and
// action, and its content. Charts in it draw their gaps in the card's
// color.
export function Section({ title, description, action, children, className, id, flush }: { title: ReactNode; description?: ReactNode; action?: ReactNode; children: ReactNode; className?: string; id?: string; flush?: boolean }) {
  return (
    <section id={id} aria-label={typeof title === "string" ? title : undefined} className={cn("flex min-w-0 flex-col overflow-hidden rounded-2xl border bg-card [--chart-surface:var(--card)]", className)}>
      {/* A title alone sits on its action's middle; with a note it lines up
          with the action's top, the note under it. */}
      <div className={cn("flex flex-col gap-3 px-4 pt-5 sm:flex-row sm:justify-between sm:px-6 sm:pt-6", description ? "sm:items-start" : "sm:min-h-14 sm:items-center sm:pt-4")}>
        <div className="min-w-0">
          <h2 className="text-section">{title}</h2>
          {description && <p className="mt-0.5 text-sm text-pretty text-muted-foreground in-[.paired]:lg:min-h-10">{description}</p>}
        </div>
        {action && <div className="flex shrink-0 flex-wrap items-center gap-2 [&>[data-variant=ghost]:last-child]:-mr-2.5">{action}</div>}
      </div>
      <div className={cn("flex min-w-0 flex-1 flex-col gap-4 pt-5", !flush && "px-4 pb-5 sm:px-6 sm:pb-6")}>{children}</div>
    </section>
  );
}

// Figure is a headline number on a ticket of its own: its icon on the stub,
// and beside it its name, the number in condensed tabular figures and a line
// under it, kept even when empty so that every figure is the same height. An
// alert colors the number.
export function Figure({ label, value, sub, tone, loading, icon: Icon }: { label: string; value: ReactNode; sub?: ReactNode; tone?: "alert"; loading?: boolean; icon?: LucideIcon }) {
  return (
    <div className={cn("ticket grid min-w-0 overflow-hidden rounded-2xl bg-ticket [--notch:6px] [--stub:3.25rem] max-sm:mask-none", Icon && "sm:grid-cols-[var(--stub)_minmax(0,1fr)]")}>
      {Icon && (
        <span className={cn("grid place-items-center border-r-2 border-dashed border-background max-sm:hidden", tone === "alert" ? "text-destructive" : "text-muted-foreground")} aria-hidden="true">
          <Icon className="size-5" />
        </span>
      )}
      <div className="flex min-w-0 flex-col p-4 sm:px-5">
        <span className="line-clamp-2 text-sm text-muted-foreground">{label}</span>
        {loading ? <Skeleton className="mt-1 h-9 w-28 bg-ticket-line/60" /> : <FigureValue value={value} tone={tone} className="mt-1" />}
        <span className="mt-1 line-clamp-2 min-h-4 text-xs text-muted-foreground tabular-nums">{sub ?? "\u00a0"}</span>
      </div>
    </div>
  );
}

// FigureValue is the number of a figure, which rises as it changes.
export function FigureValue({ value, tone, className }: { value: ReactNode; tone?: "alert"; className?: string }) {
  return (
    <span key={typeof value === "string" || typeof value === "number" ? value : undefined} className={cn("animate-[weir-rise_0.5s_var(--ease-out-quint)_backwards] truncate text-[1.375rem] leading-8 font-bold font-stretch-semi-condensed tabular-nums sm:text-[1.75rem] sm:leading-9", tone === "alert" && "text-destructive", className)}>
      {value}
    </span>
  );
}

// Figures sets headline cards side by side, 16px apart: two to a row where
// the page is narrow, and all of them, four or three, where each still has
// room for its number.
export function Figures({ children, className, columns = 4 }: { children: ReactNode; className?: string; columns?: 3 | 4 }) {
  return (
    <div className={cn("@container/figures", className)}>
      <div className={cn("stagger grid grid-cols-2 gap-4 [&>:last-child:nth-child(odd)]:col-span-2", columns === 3 ? "@2xl/figures:grid-cols-3 @2xl/figures:[&>:last-child:nth-child(odd)]:col-span-1" : "@min-[52rem]/figures:grid-cols-4 @min-[52rem]/figures:[&>:last-child:nth-child(odd)]:col-span-1")}>{children}</div>
    </div>
  );
}
