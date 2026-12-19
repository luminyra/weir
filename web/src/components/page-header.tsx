import type { ReactNode } from "react";

import { RangeSelect } from "@/components/layout/top-bar";

// PageHeader titles a page, and the document with it.
export function PageHeader({ title, description, actions }: { title: string; description?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="mb-6 flex flex-wrap items-end justify-between gap-4">
      <title>{`${title} · weir`}</title>
      <div className="min-w-0">
        <h1 className="text-heading-24">{title}</h1>
        {description && <div className="mt-1 max-w-2xl text-sm text-muted-foreground">{description}</div>}
      </div>
      <div className="flex flex-wrap items-center gap-2 empty:hidden">
        <RangeSelect />
        {actions}
      </div>
    </div>
  );
}
