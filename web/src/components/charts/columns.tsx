import { EmptyState } from "@luminyra/console/empty-state";
import { type ChartConfig, ChartContainer, ChartTooltip, ChartTooltipContent } from "@luminyra/console/ui/chart";
import { useTranslation } from "react-i18next";
import { Bar, BarChart, CartesianGrid, Cell, XAxis, YAxis } from "recharts";

export interface Column {
  label: string;
  value: number;
  color?: string;
}

// Columns draws one series of named bars, such as a histogram's bins or
// the counts of error kinds, at a fixed height, with a tooltip per bar.
export function Columns({ data, label, format, height = 200, color = "var(--chart-1)", empty }: { data: Column[]; label: string; format: (v: number) => string; height?: number; color?: string; empty?: string }) {
  const { t } = useTranslation();
  if (!data.some((d) => d.value > 0)) return <EmptyState className="p-0" style={{ height }}>{empty ?? t("common.nothingInRange")}</EmptyState>;
  const config: ChartConfig = { value: { label, color } };
  return (
    <ChartContainer config={config} className="aspect-auto w-full" style={{ height }}>
      <BarChart data={data} margin={{ top: 4, right: 8, bottom: 0, left: 0 }} barCategoryGap="22%" accessibilityLayer>
        <CartesianGrid vertical={false} stroke="var(--chart-grid)" />
        <XAxis dataKey="label" tickLine={false} axisLine={{ stroke: "var(--border)" }} tickMargin={8} interval={0} fontSize={11} />
        <YAxis tickLine={false} axisLine={false} width={44} allowDecimals={false} tickCount={4} tickFormatter={(v: number) => format(v)} />
        <ChartTooltip cursor={{ fill: "var(--muted)", opacity: 0.6 }} isAnimationActive={false} content={<ChartTooltipContent hideIndicator valueFormatter={format} />} />
        <Bar dataKey="value" radius={[4, 4, 0, 0]} maxBarSize={36} isAnimationActive={false}>
          {data.map((d) => (
            <Cell key={d.label} fill={d.color ?? "var(--color-value)"} />
          ))}
        </Bar>
      </BarChart>
    </ChartContainer>
  );
}
