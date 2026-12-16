import { ArrowLeft, CircleAlert, Inbox, LoaderCircle, type LucideIcon } from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import type { ReactNode } from "react";

import { useT } from "../lib/lang";
import { FadeIn, leave } from "./motion";

export const focus = "outline-focus focus-visible:outline-2 focus-visible:outline-offset-2";

type ButtonProps = React.ButtonHTMLAttributes<HTMLButtonElement> & {
  tone?: "primary" | "plain" | "danger" | "ghost";
  small?: boolean;
  icon?: LucideIcon;
  // busy shows a spinner in place of the icon and turns the button off.
  busy?: boolean;
};

export function Button({ tone = "plain", small, icon: Icon, busy, className = "", children, disabled, ...rest }: ButtonProps) {
  const tones = {
    primary: "bg-accent text-on-accent hover:bg-accent-hover",
    plain: "bg-surface text-ink shadow-base hover:bg-neutral-200",
    danger: "bg-surface text-danger shadow-base hover:bg-danger/10",
    ghost: "text-muted hover:bg-neutral-200 hover:text-ink",
  };
  const size = small ? "h-7 px-2.5 text-label-12" : "h-9 px-3.5 text-label-14";
  const iconSize = small ? 14 : 16;
  return (
    <button
      type="button"
      disabled={disabled || busy}
      aria-busy={busy || undefined}
      className={`press ${tones[tone]} ${size} ${focus} inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-sm whitespace-nowrap disabled:pointer-events-none disabled:opacity-50 ${className}`}
      {...rest}
    >
      {busy ? <Spinner size={iconSize} /> : Icon && <Icon size={iconSize} aria-hidden="true" />}
      {children}
    </button>
  );
}

// IconButton is a square button whose only content is an icon; label
// names it for assistive technology.
export function IconButton({ icon: Icon, label, small, className = "", ...rest }: Omit<ButtonProps, "children" | "icon"> & { icon: LucideIcon; label: string }) {
  return (
    <button
      type="button"
      aria-label={label}
      className={`press ${focus} inline-flex shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted hover:bg-neutral-200 hover:text-ink disabled:pointer-events-none disabled:opacity-50 ${small ? "size-7" : "size-9"} ${className}`}
      {...rest}
    >
      <Icon size={small ? 14 : 16} aria-hidden="true" />
    </button>
  );
}

export function Spinner({ size = 16 }: { size?: number }) {
  return <LoaderCircle size={size} aria-hidden="true" className="animate-spin" />;
}

export function Card({ title, actions, children, className = "" }: { title?: ReactNode; actions?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <section className={`material-small overflow-hidden bg-surface ${className}`}>
      {(title || actions) && (
        <header className="flex min-h-12 items-center justify-between gap-3 border-b border-line px-4 py-2.5">
          <h2 className="text-label-14">{title}</h2>
          <div className="flex items-center gap-2">{actions}</div>
        </header>
      )}
      {children}
    </section>
  );
}

export function Badge({ tone = "neutral", children }: { tone?: "neutral" | "success" | "danger" | "warning" | "accent"; children: ReactNode }) {
  const tones = {
    neutral: "bg-neutral-200 text-neutral-900",
    success: "bg-success/12 text-success",
    danger: "bg-danger/12 text-danger",
    warning: "bg-warning/15 text-warning",
    accent: "bg-accent-200 text-accent-ink",
  };
  const dot = { neutral: "bg-neutral-700", success: "bg-success", danger: "bg-danger", warning: "bg-warning", accent: "bg-accent" };
  return (
    <span className={`${tones[tone]} inline-flex h-5 items-center gap-1.5 rounded-full px-2 text-label-12 whitespace-nowrap`}>
      <span className={`size-1.5 rounded-full ${dot[tone]}`} aria-hidden="true" />
      {children}
    </span>
  );
}

export interface Column<T> {
  head: ReactNode;
  cell: (row: T) => ReactNode;
  align?: "right";
  className?: string;
}

// Table lays out rows under a header that stays in view. While loading
// with nothing to show yet it shows placeholder rows.
export function Table<T>({ rows, columns, rowKey, empty, loading }: { rows: T[]; columns: Column<T>[]; rowKey: (row: T) => string; empty?: ReactNode; loading?: boolean }) {
  const t = useT();
  if (rows.length === 0 && loading) return <SkeletonRows columns={columns.length} />;
  if (rows.length === 0) return <Empty>{empty ?? t("Nothing here yet.", "暂无数据。")}</Empty>;
  return (
    <FadeIn className="overflow-x-auto">
      <table className="w-full border-collapse text-copy-14">
        <thead>
          <tr className="border-b border-line bg-neutral-100 text-left">
            {columns.map((c, i) => (
              <th key={i} className={`sticky top-0 px-4 py-2 text-label-12 font-medium whitespace-nowrap text-muted ${c.align === "right" ? "text-right" : ""}`}>
                {c.head}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          <AnimatePresence initial={false}>
          {rows.map((r) => (
            <motion.tr key={rowKey(r)} initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, transition: leave }} className="border-b border-line transition-colors last:border-0 hover:bg-neutral-100">
              {columns.map((c, i) => (
                <td key={i} className={`px-4 py-2.5 align-middle ${c.align === "right" ? "text-right tabular-nums" : ""} ${c.className ?? ""}`}>
                  {c.cell(r)}
                </td>
              ))}
            </motion.tr>
          ))}
          </AnimatePresence>
        </tbody>
      </table>
    </FadeIn>
  );
}

export function Skeleton({ className = "" }: { className?: string }) {
  return <div className={`skeleton rounded-sm ${className}`} aria-hidden="true" />;
}

function SkeletonRows({ columns, rows = 4 }: { columns: number; rows?: number }) {
  const t = useT();
  return (
    <div className="flex flex-col divide-y divide-line" role="status" aria-label={t("Loading", "加载中")}>
      {Array.from({ length: rows }, (_, r) => (
        <div key={r} className="flex items-center gap-6 px-4 py-3.5">
          {Array.from({ length: Math.min(columns, 5) }, (_, c) => (
            <Skeleton key={c} className={`h-3.5 ${c === 0 ? "w-32" : "flex-1"}`} />
          ))}
        </div>
      ))}
    </div>
  );
}

export function Empty({ children, icon: Icon = Inbox }: { children: ReactNode; icon?: LucideIcon }) {
  return (
    <FadeIn className="flex flex-col items-center gap-2 px-4 py-12 text-center">
      <span className="flex size-10 items-center justify-center rounded-full bg-neutral-200 text-muted">
        <Icon size={18} aria-hidden="true" />
      </span>
      <p className="max-w-sm text-copy-14 text-muted">{children}</p>
    </FadeIn>
  );
}

export function ErrorNote({ error }: { error?: Error | string | null }) {
  if (!error) return null;
  const text = typeof error === "string" ? error : error.message;
  return (
    <motion.p role="alert" initial={{ opacity: 0, y: -4 }} animate={{ opacity: 1, y: 0 }} className="flex items-start gap-2 rounded-sm bg-danger/10 px-3 py-2 text-copy-14 text-danger">
      <CircleAlert size={16} className="mt-0.5 shrink-0" aria-hidden="true" />
      <span className="min-w-0 break-words">{text}</span>
    </motion.p>
  );
}

export function PageHeader({ title, description, actions }: { title: string; description?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="mb-6 flex flex-wrap items-end justify-between gap-4">
      <div className="min-w-0">
        <h1 className="text-heading-24">{title}</h1>
        {description && <div className="mt-1 max-w-2xl text-copy-14 text-muted">{description}</div>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

// Meter shows how much of a limit is used, coloured as it fills.
export function Meter({ used, limit, label }: { used: number; limit: number; label?: ReactNode }) {
  const pct = limit > 0 ? Math.min(100, (used / limit) * 100) : 0;
  const tone = pct >= 90 ? "bg-danger" : pct >= 70 ? "bg-warning" : "bg-accent";
  return (
    <div className="flex min-w-40 flex-col gap-1">
      {label && <div className="flex justify-between gap-3 text-label-12 text-muted tabular-nums">{label}</div>}
      <div className="h-1.5 overflow-hidden rounded-full bg-neutral-300" role="meter" aria-valuenow={Math.round(pct)} aria-valuemin={0} aria-valuemax={100}>
        <motion.div className={`h-full rounded-full transition-colors ${tone}`} initial={{ width: 0 }} animate={{ width: `${pct}%` }} transition={{ duration: 0.4, ease: "easeOut" }} />
      </div>
    </div>
  );
}

// Stat is a headline number, with a line under it and, optionally, a
// small trend beside it.
export function Stat({ label, value, sub, icon: Icon, loading, trend }: { label: string; value: ReactNode; sub?: ReactNode; icon?: LucideIcon; loading?: boolean; trend?: ReactNode }) {
  return (
    <div className="material-small flex flex-col gap-1 bg-surface px-4 py-3.5">
      <span className="flex items-center justify-between gap-2 text-label-12 text-muted">
        {label}
        {Icon && <Icon size={15} aria-hidden="true" />}
      </span>
      <div className="flex items-end justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1">
          {loading ? <Skeleton className="my-1 h-6 w-24" /> : <FadeIn as="span" className="text-heading-24 tabular-nums">{value}</FadeIn>}
          {sub && <span className="truncate text-label-12 text-muted">{sub}</span>}
        </div>
        {trend && !loading && <div className="hidden shrink-0 sm:block">{trend}</div>}
      </div>
    </div>
  );
}

export function Mono({ children }: { children: ReactNode }) {
  return <code className="font-mono text-[13px] text-ink">{children}</code>;
}

// BackLink leads from a detail page back to its list.
export function BackLink({ href, children }: { href: string; children: ReactNode }) {
  return (
    <a href={href} className={`${focus} group inline-flex items-center gap-1 rounded-[3px] text-muted transition-colors hover:text-ink`}>
      <ArrowLeft size={14} className="transition-transform group-hover:-translate-x-0.5" aria-hidden="true" />
      {children}
    </a>
  );
}

// Logo is weir's mark, the same art as its README and the Luminyra site.
export function Logo({ className = "" }: { className?: string }) {
  return <img src={`${import.meta.env.BASE_URL}logo.webp`} alt="" width={64} height={64} className={`rounded-[22%] shadow-base ${className}`} />;
}
