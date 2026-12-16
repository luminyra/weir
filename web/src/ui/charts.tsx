import { motion } from "motion/react";
import { useState } from "react";

export interface Point {
  label: string;
  value: number;
  title: string;
}

// Bars draws one bar per point, such as cost per day. A thin chart needs
// no library: the bars are flex children scaled to the largest value.
export function Bars({ points, height = 140, empty }: { points: Point[]; height?: number; empty: string }) {
  const [hover, setHover] = useState<number | null>(null);
  const max = Math.max(0, ...points.map((p) => p.value));
  if (points.length === 0 || max === 0) {
    return (
      <div className="flex items-center justify-center text-copy-14 text-muted" style={{ height }}>
        {empty}
      </div>
    );
  }
  const shown = hover === null ? null : points[hover];
  return (
    <div>
      <div className="flex items-end gap-[3px]" style={{ height }} onMouseLeave={() => setHover(null)}>
        {points.map((p, i) => (
          <div
            key={p.label}
            className="flex h-full flex-1 items-end"
            onMouseEnter={() => setHover(i)}
            aria-label={p.title}
          >
            <motion.div
              className={`w-full rounded-t-[3px] transition-colors ${hover === i ? "bg-accent-hover" : "bg-accent"}`}
              initial={{ height: 0 }}
              animate={{ height: `${Math.max(2, (p.value / max) * 100)}%` }}
              transition={{ duration: 0.4, ease: "easeOut", delay: Math.min(i * 0.008, 0.25) }}
            />
          </div>
        ))}
      </div>
      <div className="mt-2 flex justify-between text-label-12 text-muted">
        <span>{points[0].label}</span>
        <span className="text-ink">{shown?.title ?? ""}</span>
        <span>{points[points.length - 1].label}</span>
      </div>
    </div>
  );
}

// fillDays returns a point for each UTC day from from to to, the days
// weir groups usage by, so quiet days show as gaps rather than vanish.
export function fillDays(from: string, to: string, values: Map<string, number>, title: (day: string, v: number) => string): Point[] {
  const out: Point[] = [];
  const d = new Date(from + "T00:00:00Z");
  const end = new Date(to + "T00:00:00Z");
  for (let i = 0; d <= end && i < 400; i++) {
    const key = d.toISOString().slice(0, 10);
    const v = values.get(key) ?? 0;
    out.push({ label: key.slice(5), value: v, title: title(key, v) });
    d.setUTCDate(d.getUTCDate() + 1);
  }
  return out;
}
