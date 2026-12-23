import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { IdTicket, IdTicketSkeleton } from "@luminyra/console/id-ticket";
import { Alert, AlertDescription, AlertTitle } from "@luminyra/console/ui/alert";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@luminyra/console/ui/card";
import { Spinner } from "@luminyra/console/ui/spinner";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { Ban, Link2, Power, Trash2, Unplug } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";

import { PresetMark } from "@/components/brand";
import { Traffic } from "@/components/traffic";
import { api, enc, type Provider, type Quota } from "@/lib/api";
import { presetsQuery, proxiesQuery } from "@/lib/queries";

import { Credentials } from "./credentials";
import { ProviderState } from "./index";
import { ProviderModels } from "./models";
import { ProviderSettings } from "./provider-settings";
import { Quotas } from "./quotas";
import { signsIn } from "./sign-in";
import { TestPanel } from "./test-panel";

const route = getRouteApi("/admin/providers/$name");

// ProviderDetail shows one provider: its endpoints, credential pool and a
// test request on the left, and how it is doing on the right: its state,
// its last two weeks of traffic and what is left of its allowances.
export function ProviderDetail() {
  const { t } = useTranslation();
  const { name } = route.useParams();
  const { test: justAdded } = route.useSearch();
  const [rerun, setRerun] = useState(0);
  const navigate = useNavigate();
  const path = `/weir/v1/admin/providers/${enc(name)}`;
  const provider = useQuery({ queryKey: ["provider", name], queryFn: () => api.get<Provider>(path) });
  const quotas = useQuery({ queryKey: ["provider-quota", name], queryFn: () => api.get<{ quotas: Quota[] }>(`${path}/quota`).then((r) => r.quotas ?? []), retry: false });
  const toggle = useMutation({ mutationFn: (disabled: boolean) => api.patch(path, { disabled }) });
  const presets = useQuery(presetsQuery);
  const p = provider.data;
  const endpoints = Object.entries(p?.resolved_endpoints ?? p?.endpoints ?? {});
  const proxies = useQuery({ ...proxiesQuery, enabled: !!p?.proxy_id });
  const pool = p?.proxy_id ? proxies.data?.find((x) => x.id === p.proxy_id) : undefined;
  const search = p && webSearch(p, presets.data?.find((x) => x.id === p.preset)?.web_search);
  return (
    <>
      {provider.isPending && <IdTicketSkeleton />}
      {p && <IdTicket
        name={name}
        mark={<PresetMark preset={p.preset} size="xl" />}
        status={<ProviderState p={p} />}
        description={p.preset ? t("providers.fromPreset", { preset: p.preset }) : t("providers.custom")}
        label={t("providers.endpoints")}
        facts={[
          ...endpoints.map(([dialect, url]): [string, ReactNode] => [dialect, <span key={dialect} className="font-mono text-xs leading-5 font-normal break-all">{url}</span>]),
          [
            t("providers.proxy"),
            <span key="proxy" className="flex min-w-0 flex-wrap items-center gap-x-2">
              {pool ? (
                <Link to="/proxies" className="text-link inline-flex min-w-0 items-center gap-1.5">
                  <span className={pool.state === "up" ? "size-2 shrink-0 rounded-full bg-success" : pool.state === "down" ? "size-2 shrink-0 rounded-full bg-destructive" : "size-2 shrink-0 rounded-full bg-muted-foreground/40"} aria-hidden="true" />
                  {pool.name}
                  <span className="truncate font-mono text-xs font-normal text-muted-foreground">{new URL(pool.url).host}</span>
                </Link>
              ) : p.proxy ? (
                <span className="font-mono text-xs font-normal break-all">{p.proxy}</span>
              ) : (
                <span className="font-normal text-muted-foreground">{t("providers.proxyNone")}</span>
              )}
              <ProviderSettings provider={p} path={path} preset={presets.data?.find((x) => x.id === p.preset)} trigger={<Button size="xs" variant="ghost" className="-my-1 -ml-2 text-link">{p.proxy || p.proxy_id ? t("common.edit") : t("providers.setProxy")}</Button>} />
            </span>,
          ],
          [
            t("providers.webSearch"),
            search ? (
              <span key="search" className="flex flex-wrap items-center gap-2">
                <Badge variant={search.mode === "native" ? "success" : "outline"}>{t(`providers.webSearchMode.${search.mode}`)}</Badge>
                {search.adapter && <span className="font-mono text-xs font-normal">{search.adapter}</span>}
              </span>
            ) : (
              <span key="search" className="font-normal text-muted-foreground">{t("providers.webSearchNone")}</span>
            ),
          ],
        ]}
        actions={
            <>
              <ProviderSettings provider={p} path={path} preset={presets.data?.find((x) => x.id === p.preset)} onTest={() => setRerun((n) => n + 1)} />
              <Button variant="outline" disabled={toggle.isPending} onClick={() => toggle.mutate(!p.disabled)}>
                {toggle.isPending ? <Spinner data-icon="inline-start" /> : <Power data-icon="inline-start" />}
                {p.disabled ? t("common.turnOn") : t("common.turnOff")}
              </Button>
              <ConfirmDialog
                trigger={
                  <Button variant="destructive">
                    <Trash2 data-icon="inline-start" />
                    {t("common.delete")}
                  </Button>
                }
                description={t("providers.deleteConfirm", { name })}
                onConfirm={() => api.del(path)}
                onDone={() => void navigate({ to: "/providers" })}
              />
            </>
        }
      />}
      <ErrorAlert error={provider.error} className="mb-4" />
      {p && (
        <div className="grid items-start gap-6 2xl:grid-cols-[minmax(0,1fr)_22rem]">
          <div className="flex min-w-0 flex-col gap-6">
            {p.disabled && (
              <Alert variant="destructive">
                <Ban />
                <AlertTitle>{t("providers.turnedOff")}</AlertTitle>
                {(p.disabled_reason || p.disabled_by === "auto") && (
                  <AlertDescription>
                    {p.disabled_reason}
                    {p.disabled_by === "auto" && <p>{t("providers.autoOff")}</p>}
                  </AlertDescription>
                )}
              </Alert>
            )}
            {p.proxy_down && (
              <Alert variant="destructive">
                <Unplug />
                <AlertTitle>{t("providers.proxyDownTitle", { name: pool?.name ?? "…" })}</AlertTitle>
                <AlertDescription>
                  {t("providers.proxyDownBody")}
                  {pool?.check?.error && <p className="font-mono text-xs break-all">{pool.check.error}</p>}
                </AlertDescription>
              </Alert>
            )}
            {p.preset !== "codex" && <Credentials provider={p} path={path} platform={presets.data?.find((x) => x.id === p.preset)?.platform} />}
            <ProviderModels provider={p} path={path} />
            {!signsIn(p.preset) && <TestPanel rerun={rerun} path={path} preset={p.preset} credentials={p.credentials ?? []} auto={justAdded === 1 && (p.credentials?.length ?? 0) > 0} onAuto={() => void navigate({ to: ".", search: {}, replace: true })} />}
          </div>
          <aside className="order-first grid items-start gap-6 md:grid-cols-2 md:max-2xl:[&>:only-child]:col-span-2 2xl:sticky 2xl:top-20 2xl:order-none 2xl:flex 2xl:flex-col" aria-label={t("providers.liveStatus")}>
            <Card size="sm">
              <CardHeader>
                <CardTitle>{t("providers.liveStatus")}</CardTitle>
              </CardHeader>
              <CardContent>
                <Traffic by="provider" name={p.name} />
              </CardContent>
            </Card>
            {p.preset === "codex" && (
              <Alert>
                <Link2 />
                <AlertTitle>{t("providers.chatGPTSignIn")}</AlertTitle>
                <AlertDescription>{t("providers.codexTest")}</AlertDescription>
              </Alert>
            )}
            {(quotas.data?.length ?? 0) > 0 && <Quotas name={name} path={path} quotas={quotas.data ?? []} />}
          </aside>
        </div>
      )}
    </>
  );
}
// webSearch is how a provider serves requests that ask to search: its own
// setting, else its preset's adapters; undefined when it cannot search.
function webSearch(p: Provider, preset?: Record<string, string>): { mode: "native" | "off" | "reject"; adapter: string } | undefined {
  const adapter = p.web_search?.adapter || Object.values(preset ?? {}).join(", ");
  const mode = p.web_search?.mode || (adapter ? "native" : undefined);
  return mode ? { mode, adapter: mode === "native" ? adapter : "" } : undefined;
}
