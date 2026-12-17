// color is the palette's slot for a series (see styles.css). Series take
// the slots in a fixed order, so a series keeps its color whatever else is
// shown; past six, the rest fold into "Other", slot -1.
export function color(slot: number): string {
  return slot < 0 ? "var(--chart-other)" : `var(--chart-${(slot % 6) + 1})`;
}
