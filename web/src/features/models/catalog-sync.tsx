import { Button } from "@luminyra/console/ui/button";
import { Spinner } from "@luminyra/console/ui/spinner";
import { useMutation, useQuery } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { api } from "@/lib/api";
import { relative } from "@/lib/format";
import { qk } from "@/lib/query-keys";

interface Source {
  source: string;
  models: number;
  synced_at?: string;
  error?: string;
  added?: number;
  removed?: number;
  repriced?: number;
}

// CatalogSync shows when the model catalogs were last read and reads them
// now, saying what changed.
export function CatalogSync() {
  const { t } = useTranslation();
  const catalog = useQuery({ queryKey: qk.catalog(), queryFn: () => api.get<{ sources?: Source[]; models: number }>("/weir/v1/admin/catalog") });
  const sync = useMutation({
    mutationFn: () => api.post<{ sources?: Source[] }>("/weir/v1/admin/catalog/sync"),
    // A sync changes the catalog's prices and nothing an admin set.
    meta: { invalidates: [qk.catalog(), ["catalog-model"], qk.presetModels(), qk.modelsUnpriced()] },
    onSuccess: (r) => {
      const s = r.sources ?? [];
      const failed = s.find((x) => x.error);
      const sum = (k: "added" | "removed" | "repriced") => s.reduce((n, x) => n + (x[k] ?? 0), 0);
      if (failed) toast.error(t("catalog.failed", { source: failed.source, error: failed.error }));
      else toast.success(t("catalog.synced", { added: sum("added"), removed: sum("removed"), repriced: sum("repriced") }));
    },
  });
  const last = (catalog.data?.sources ?? []).map((s) => s.synced_at).filter(Boolean).sort().at(-1);
  return (
    <div className="flex items-center gap-3">
      {last && <span className="text-xs text-muted-foreground max-sm:hidden">{t("catalog.last", { when: relative(last), models: catalog.data?.models ?? 0 })}</span>}
      <Button variant="outline" disabled={sync.isPending} onClick={() => sync.mutate()}>
        {sync.isPending ? <Spinner /> : <RefreshCw />}
        {t("catalog.sync")}
      </Button>
    </div>
  );
}
