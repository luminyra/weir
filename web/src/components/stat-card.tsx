import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";

import { FadeIn } from "@/components/motion";
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";

// StatCard is a headline number, with a line under it and, optionally, a
// small trend beside it.
export function StatCard({ label, value, sub, icon: Icon, loading, trend }: { label: string; value: ReactNode; sub?: ReactNode; icon?: LucideIcon; loading?: boolean; trend?: ReactNode }) {
  return (
    <Card size="sm">
      <CardHeader>
        <CardDescription>{label}</CardDescription>
        {Icon && (
          <CardAction className="text-muted-foreground">
            <Icon className="size-4" aria-hidden="true" />
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="flex-row items-end justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1">
          {loading ? (
            <Skeleton className="my-1 h-6 w-24" />
          ) : (
            <FadeIn>
              <CardTitle className="text-heading-24 tabular-nums">{value}</CardTitle>
            </FadeIn>
          )}
          {sub && <span className="truncate text-xs text-muted-foreground">{sub}</span>}
        </div>
        {trend && !loading && <div className="hidden shrink-0 sm:block">{trend}</div>}
      </CardContent>
    </Card>
  );
}
