import { EmptyState } from "@luminyra/console/empty-state";
import { FadeIn } from "@luminyra/console/motion";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

export interface Share {
  key: string;
  label: ReactNode;
  value: number;
  // color marks the item's identity; without one, the bar is the quiet
  // ink and the label alone names it.
  color?: string;
}

// BarList ranks parts of a whole as horizontal bars, each with its value
// and share: a chart whose labels stay text, however long.
export function BarList({ items, format, empty }: { items: Share[]; format: (v: number) => string; empty?: ReactNode }) {
  const { t } = useTranslation();
  const total = items.reduce((n, i) => n + i.value, 0);
  const max = Math.max(0, ...items.map((i) => i.value));
  if (max === 0) {
    return (
      <EmptyState>{empty ?? t("common.nothingHere")}</EmptyState>
    );
  }
  return (
    <FadeIn>
    <ul className="flex flex-col gap-3">
      {items.map((i) => (
        <li key={i.key} className="flex flex-col gap-1.5">
          <div className="flex items-baseline justify-between gap-3 text-sm">
            <span className="flex min-w-0 items-center gap-2">
              {i.color && <span className="size-2.5 shrink-0 rounded-[3px] bg-(--bar)" style={{ "--bar": i.color } as React.CSSProperties} aria-hidden="true" />}
              <span className="truncate">{i.label}</span>
            </span>
            <span className="shrink-0 tabular-nums">
              {format(i.value)}
              <span className="ml-2 inline-block w-11 text-right text-xs text-muted-foreground">{total ? `${Math.round((i.value / total) * 100)}%` : ""}</span>
            </span>
          </div>
          <div className="h-1.5 overflow-hidden rounded-full bg-muted">
            <div className="h-full w-(--share) rounded-full bg-(--bar)" style={{ "--bar": i.color ?? "var(--chart-quiet)", "--share": `${(i.value / max) * 100}%` } as React.CSSProperties} />
          </div>
        </li>
      ))}
    </ul>
    </FadeIn>
  );
}
