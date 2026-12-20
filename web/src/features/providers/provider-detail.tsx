import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { Ban, Link2, Power, Trash2, Unplug } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { PresetMark } from "@/components/brand";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { ErrorAlert } from "@/components/error-alert";
import { PageHeader } from "@/components/page-header";
import { Section } from "@/components/section";
import { Traffic } from "@/components/traffic";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { api, enc, type Provider, type Quota } from "@/lib/api";
import { presetsQuery, proxiesQuery } from "@/lib/queries";

import { Credentials } from "./credentials";
import { ProviderModels } from "./models";
import { ProviderState } from "./index";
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
      <PageHeader
        title={name}
        icon={p && <PresetMark preset={p.preset} size="lg" tile />}
        description={p && (p.preset ? t("providers.fromPreset", { preset: p.preset }) : t("providers.custom"))}
        actions={
          p && (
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
          )
        }
      />
      <ErrorAlert error={provider.error} className="mb-4" />
      {provider.isPending && <Skeleton className="h-40 w-full" />}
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
            <Section title={t("providers.endpoints")}>
              <dl className="grid grid-cols-1 gap-x-4 gap-y-1 text-sm sm:grid-cols-[minmax(0,7rem)_1fr] sm:gap-y-2 [&>div>dd]:max-sm:mb-2">
                {endpoints.map(([k, u]) => (
                  <div key={k} className="contents">
                    <dt className="text-muted-foreground">{k}</dt>
                    <dd className="min-w-0 font-mono text-xs leading-5 break-all">{u}</dd>
                  </div>
                ))}
                <div className="contents">
                  <dt className="text-muted-foreground">{t("providers.proxy")}</dt>
                  <dd className="flex min-w-0 items-center gap-2 text-xs leading-5">
                    {pool ? (
                      <Link to="/proxies" className="inline-flex items-center gap-1.5 text-link hover:underline">
                        <span className={pool.state === "up" ? "size-2 rounded-full bg-success" : pool.state === "down" ? "size-2 rounded-full bg-destructive" : "size-2 rounded-full bg-muted-foreground/40"} aria-hidden="true" />
                        {pool.name}
                        <span className="font-mono text-muted-foreground">{new URL(pool.url).host}</span>
                      </Link>
                    ) : p.proxy ? (
                      <span className="font-mono break-all">{p.proxy}</span>
                    ) : (
                      <span className="text-muted-foreground">{t("providers.proxyNone")}</span>
                    )}
                    <ProviderSettings provider={p} path={path} preset={presets.data?.find((x) => x.id === p.preset)} trigger={<Button size="xs" variant="ghost" className="text-link">{p.proxy || p.proxy_id ? t("common.edit") : t("providers.setProxy")}</Button>} />
                  </dd>
                </div>
                <div className="contents">
                  <dt className="text-muted-foreground">{t("providers.webSearch")}</dt>
                  <dd className="min-w-0 text-xs leading-5">
                    {search ? (
                      <>
                        <Badge variant={search.mode === "native" ? "success" : "outline"}>{t(`providers.webSearchMode.${search.mode}`)}</Badge>
                        {search.adapter && <span className="ml-2 font-mono">{search.adapter}</span>}
                      </>
                    ) : (
                      <span className="text-muted-foreground">{t("providers.webSearchNone")}</span>
                    )}
                  </dd>
                </div>
              </dl>
            </Section>
            {p.preset !== "codex" && <Credentials provider={p} path={path} platform={presets.data?.find((x) => x.id === p.preset)?.platform} />}
            <ProviderModels provider={p} path={path} />
            {!signsIn(p.preset) && <TestPanel rerun={rerun} path={path} preset={p.preset} credentials={p.credentials ?? []} auto={justAdded === 1 && (p.credentials?.length ?? 0) > 0} onAuto={() => void navigate({ to: ".", search: {}, replace: true })} />}
          </div>
          <aside className="order-first grid items-start gap-6 md:grid-cols-2 2xl:sticky 2xl:top-20 2xl:order-none 2xl:flex 2xl:flex-col" aria-label={t("providers.liveStatus")}>
            <Card size="sm">
              <CardHeader>
                <CardTitle>{t("providers.liveStatus")}</CardTitle>
                <CardAction>
                  <ProviderState p={p} />
                </CardAction>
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
