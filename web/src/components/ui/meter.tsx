import { Meter as MeterPrimitive } from "@base-ui/react/meter"
import { cn } from "cn"

// Meter shows how much of a limit is used, such as a budget's spend,
// turning amber at 70% and red at 90%. It is shadcn's Progress over Base
// UI's Meter, whose role is a meter rather than a task's progress.
function Meter({
  className,
  children,
  value,
  max,
  ...props
}: MeterPrimitive.Root.Props) {
  const share = max ? value / max : 0
  return (
    <MeterPrimitive.Root
      value={Math.min(value, max ?? value)}
      max={max}
      data-slot="meter"
      data-level={share >= 0.9 ? "full" : share >= 0.7 ? "high" : undefined}
      className={cn("group/meter flex min-w-40 flex-col gap-1", className)}
      {...props}
    >
      {children}
      <MeterPrimitive.Track
        data-slot="meter-track"
        className="relative h-1.5 w-full overflow-hidden rounded-full bg-muted"
      >
        <MeterPrimitive.Indicator
          data-slot="meter-indicator"
          className="h-full rounded-full bg-primary transition-all group-data-[level=full]/meter:bg-destructive group-data-[level=high]/meter:bg-warning"
        />
      </MeterPrimitive.Track>
    </MeterPrimitive.Root>
  )
}

// MeterLabel lays out a meter's caption, its parts spread apart.
function MeterLabel({ className, ...props }: MeterPrimitive.Label.Props) {
  return (
    <MeterPrimitive.Label
      data-slot="meter-label"
      className={cn("flex justify-between gap-3 text-xs font-medium text-muted-foreground tabular-nums", className)}
      {...props}
    />
  )
}

export { Meter, MeterLabel }
