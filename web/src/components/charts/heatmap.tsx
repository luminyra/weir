import { EmptyState } from "@luminyra/console/empty-state";
import { ease } from "@luminyra/console/motion";
import { cn } from "cn";
import { motion, useReducedMotion } from "motion/react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { count } from "@/lib/format";

// Heatmap shows requests by weekday and hour as a grid of cells, one
// sequential hue from faint to strong (the river's), with the count of
// the cell pointed at. Cells are square up to a size, so the grid fills
// its card without growing tall on a wide screen.
export function Heatmap({ grid, empty }: { grid: number[][]; empty?: string }) {
  const { t, i18n } = useTranslation();
  const still = useReducedMotion() ?? false;
  const [at, setAt] = useState<{ d: number; h: number } | null>(null);
  const max = Math.max(0, ...grid.flat());
  if (max === 0) return <EmptyState className="p-0" style={{ height: 240 }}>{empty ?? t("common.nothingInRange")}</EmptyState>;
  // Weekday names, Monday first, in the console's language.
  const monday = new Date(2026, 11, 14);
  const days = Array.from({ length: 7 }, (_, i) => new Date(monday.getTime() + i * 86400000).toLocaleDateString(i18n.language, { weekday: "short" }));
  const level = (n: number) => (n === 0 ? 0 : 0.15 + 0.85 * Math.sqrt(n / max));
  const shown = at ? grid[at.d][at.h] : undefined;
  return (
    <div className="flex flex-col gap-3">
      <div className="grid grid-cols-[2.5rem_repeat(24,minmax(0,1fr))] grid-rows-[repeat(7,26px)_auto] gap-[3px]" role="img" aria-label={t("insights.heatLabel")} onPointerLeave={() => setAt(null)}>
        {grid.map((row, d) => (
          <div key={d} className="contents">
            <span className="self-center pr-1 text-[11px] text-muted-foreground">{days[d]}</span>
            {row.map((n, h) => (
              <motion.span
                key={h}
                className={cn("rounded-[3px] bg-(--cell)", at?.d === d && at?.h === h && "ring-2 ring-foreground/60")}
                style={{ "--cell": n === 0 ? "var(--muted)" : `color-mix(in oklch, var(--chart-1) ${Math.round(level(n) * 100)}%, var(--muted))` } as React.CSSProperties}
                initial={still ? false : { opacity: 0 }}
                animate={{ opacity: 1 }}
                transition={{ duration: 0.3, ease, delay: (d * 24 + h) * 0.002 }}
                onPointerEnter={() => setAt({ d, h })}
              />
            ))}
          </div>
        ))}
        <span />
        {Array.from({ length: 24 }, (_, h) => (
          <span key={h} className="text-center text-[10px] text-muted-foreground tabular-nums">{h % 3 === 0 ? h : ""}</span>
        ))}
      </div>
      <div className="flex items-center justify-between gap-4 text-xs text-muted-foreground">
        <span className="tabular-nums">{at ? t("insights.heatAt", { day: days[at.d], hour: at.h, count: shown ?? 0, value: count(shown ?? 0) }) : t("insights.heatHint")}</span>
        <span className="flex items-center gap-1.5">
          {t("insights.less")}
          {[0.15, 0.4, 0.65, 1].map((l) => (
            <span key={l} className="size-3 rounded-[3px] bg-(--cell)" style={{ "--cell": `color-mix(in oklch, var(--chart-1) ${l * 100}%, var(--muted))` } as React.CSSProperties} />
          ))}
          {t("insights.more")}
        </span>
      </div>
    </div>
  );
}
