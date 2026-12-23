import { Line, LineChart, YAxis } from "recharts";

// Sparkline draws a small trend without axes, for a table cell or a stat.
export function Sparkline({ values, stroke = "var(--chart-1)", width = 96, height = 24 }: { values: number[]; stroke?: string; width?: number; height?: number }) {
  // No trend is a flat baseline of the same size, not a dash.
  if (values.length < 2 || values.every((v) => v === 0))
    return (
      <span className="inline-flex items-center align-middle" style={{ width, height }} aria-hidden="true">
        <span className="block h-px w-full bg-border" />
      </span>
    );
  const data = values.map((v, i) => ({ x: i, v }));
  return (
    <span className="inline-block align-middle" aria-hidden="true">
      <LineChart accessibilityLayer={false} width={width} height={height} data={data} margin={{ top: 2, right: 2, bottom: 2, left: 2 }}>
        <YAxis hide domain={[0, "dataMax"]} />
        <Line dataKey="v" type="monotone" stroke={stroke} strokeWidth={1.5} dot={false} isAnimationActive={false} />
      </LineChart>
    </span>
  );
}
