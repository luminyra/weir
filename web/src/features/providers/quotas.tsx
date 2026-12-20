import { useMutation } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { useTranslation } from "react-i18next";

import { When } from "@/components/when";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Meter, MeterLabel } from "@/components/ui/meter";
import { Spinner } from "@/components/ui/spinner";
import { api, type Quota } from "@/lib/api";
import { relative } from "@/lib/format";

// Quotas is what the provider says is left of each credential's
// allowance.
export function Quotas({ name, path, quotas }: { name: string; path: string; quotas: Quota[] }) {
  const { t } = useTranslation();
  // Reading again changes no list but this provider's quotas.
  const refresh = useMutation({ meta: { invalidates: [["provider-quota", name]] }, mutationFn: () => api.post(`${path}/quota/refresh`) });
  return (
    <Card size="sm">
      <CardHeader>
        <CardTitle>{t("providers.quotas")}</CardTitle>
        <CardAction>
          <Button size="sm" variant="ghost" disabled={refresh.isPending} onClick={() => refresh.mutate()}>
            {refresh.isPending ? <Spinner data-icon="inline-start" /> : <RefreshCw data-icon="inline-start" />}
            {t("providers.readNow")}
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent>
        <ul className="flex flex-col gap-4">
          {quotas.map((q) => (
            <li key={q.credential_id ?? q.credential} className="flex flex-col gap-2">
              <div className="flex items-center justify-between gap-2">
                <span className="flex min-w-0 items-center gap-2">
                  <span className="truncate font-medium">{q.credential}</span>
                  {q.plan && <Badge variant="outline">{t("providers.plan", { plan: q.plan })}</Badge>}
                </span>
                {q.error ? <Badge variant="destructive">{t("overview.readFailed")}</Badge> : q.exhausted ? <Badge variant="destructive">{t("common.spent")}</Badge> : <Badge variant="success">{t("providers.available")}</Badge>}
              </div>
              {q.error && <p className="line-clamp-3 text-xs break-words text-destructive">{q.error}</p>}
              {(q.windows ?? []).map((w) => (
                <Meter key={w.name} value={w.used} max={w.limit}>
                  <MeterLabel>
                    <span>{w.name}</span>
                    <span>{w.resets_at ? t("providers.renews", { when: relative(w.resets_at) }) : `${Math.round((w.used / Math.max(1, w.limit)) * 100)}%`}</span>
                  </MeterLabel>
                </Meter>
              ))}
              {q.balance !== undefined && (
                <span className="flex flex-wrap items-center gap-2 text-sm tabular-nums">
                  <span className={q.low_balance !== undefined && q.balance < q.low_balance ? "text-destructive" : undefined}>
                    {t("providers.balance", { value: `${q.balance.toLocaleString(undefined, { maximumFractionDigits: 2 })} ${q.currency ?? ""}`.trim() })}
                  </span>
                  {q.estimated && <Badge variant="outline">{t("providers.estimated")}</Badge>}
                  {q.low_balance !== undefined && <span className="text-xs text-muted-foreground">{t("providers.lowMark", { value: q.low_balance.toLocaleString() })}</span>}
                </span>
              )}
              {q.rests_until && <span className="text-xs text-destructive">{t("providers.restsUntil", { when: relative(q.rests_until) })}</span>}
              {q.read_at && (
                <span className="text-xs text-muted-foreground">
                  {t("providers.readAgo")} <When value={q.read_at} ago />
                </span>
              )}
            </li>
          ))}
        </ul>
      </CardContent>
    </Card>
  );
}
