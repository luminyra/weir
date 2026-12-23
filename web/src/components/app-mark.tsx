import { initials } from "@luminyra/console/lib/avatar";
import { cn } from "cn";

import type { Application } from "@/lib/api";
import { useAppTint } from "@/lib/queries";

const sizes = { sm: "size-7 rounded-lg text-xs", md: "size-9 rounded-xl text-sm" } as const;

// AppMark stands for an application: its letters on its own tint.
export function AppMark({ app, size = "md", className }: { app: Pick<Application, "id" | "name">; size?: keyof typeof sizes; className?: string }) {
  const tint = useAppTint(app.id);
  return (
    <span className={cn("grid shrink-0 place-items-center font-semibold", sizes[size], tint, className)} aria-hidden="true">
      {initials(app.name)}
    </span>
  );
}
