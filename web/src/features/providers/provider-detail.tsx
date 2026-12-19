import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, useNavigate } from "@tanstack/react-router";
import { Ban, Ellipsis, ExternalLink, FlaskConical, KeyRound, Link2, Pencil, Plus, Power, RefreshCw, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { InlineNumber } from "@/components/inline-number";
import { PageHeader } from "@/components/page-header";
import { Section } from "@/components/section";
import { Traffic } from "@/components/traffic";
import { SelectDropdown } from "@/components/select-dropdown";
import { When } from "@/components/when";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Meter, MeterLabel } from "@/components/ui/meter";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { api, type Credential, enc, type Provider, type Quota } from "@/lib/api";
import { presetsQuery } from "@/lib/queries";
import { relative } from "@/lib/format";
import { json, required, whole } from "@/lib/schemas";

import { ProviderState } from "./index";

const route = getRouteApi("/admin/providers/$name");

// ProviderDetail shows one provider: its endpoints, credential pool and a
// test request on the left, and how it is doing on the right: its state,
// its last two weeks of traffic and what is left of its allowances.
export function ProviderDetail() {
  const { t } = useTranslation();
  const { name } = route.useParams();
  const navigate = useNavigate();
  const path = `/weir/v1/admin/providers/${enc(name)}`;
  const provider = useQuery({ queryKey: ["provider", name], queryFn: () => api.get<Provider>(path) });
  const quotas = useQuery({ queryKey: ["provider-quota", name], queryFn: () => api.get<{ quotas: Quota[] }>(`${path}/quota`).then((r) => r.quotas ?? []), retry: false });
  const toggle = useMutation({ mutationFn: (disabled: boolean) => api.patch(path, { disabled }) });
  const presets = useQuery(presetsQuery);
  const p = provider.data;
  const endpoints = Object.entries(p?.resolved_endpoints ?? p?.endpoints ?? {});
  const search = p && webSearch(p, presets.data?.find((x) => x.id === p.preset)?.web_search);
  return (
    <>
      <PageHeader
        title={name}
        description={p && (p.preset ? t("providers.fromPreset", { preset: p.preset }) : t("providers.custom"))}
        actions={
          p && (
            <>
              <EditProvider provider={p} path={path} />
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
        <div className="grid items-start gap-10 lg:grid-cols-[minmax(0,1fr)_19rem] lg:gap-8 xl:grid-cols-[minmax(0,1fr)_21rem]">
          <div className="flex min-w-0 flex-col gap-10">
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
            <Section title={t("providers.endpoints")}>
              <dl className="grid grid-cols-[minmax(0,7rem)_1fr] gap-x-4 gap-y-2 text-sm">
                {endpoints.map(([k, u]) => (
                  <div key={k} className="contents">
                    <dt className="text-muted-foreground">{k}</dt>
                    <dd className="min-w-0 font-mono text-xs leading-5 break-all">{u}</dd>
                  </div>
                ))}
                {p.proxy && (
                  <div className="contents">
                    <dt className="text-muted-foreground">{t("providers.proxy")}</dt>
                    <dd className="min-w-0 font-mono text-xs leading-5 break-all">{p.proxy}</dd>
                  </div>
                )}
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
            {p.preset !== "codex" && <Credentials provider={p} path={path} />}
            {p.preset !== "codex" && p.preset !== "chatgpt-plan" && p.preset !== "claude-oauth" && <TestPanel path={path} credentials={p.credentials ?? []} />}
          </div>
          <aside className="order-first flex flex-col gap-6 lg:sticky lg:top-20 lg:order-none" aria-label={t("providers.liveStatus")}>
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
            {(quotas.data?.length ?? 0) > 0 && <Quotas path={path} quotas={quotas.data ?? []} />}
          </aside>
        </div>
      )}
    </>
  );
}

const linkSchema = z.object({ label: required, callback: required });

// BrowserLink links a billing account to a provider. Weir
// makes a sign-in link, and the admin pastes back the loopback URL the
// browser lands on after signing in.
function BrowserLink({ path, claude }: { path: string; claude: boolean }) {
  const [profile, setProfile] = useState("");
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(linkSchema), defaultValues: { label: "", callback: "" } });
  const start = useMutation({
    meta: { inline: true },
    mutationFn: async () => {
      // The window opens now, while the click still allows it, and goes
      // to the sign-in page once weir has made the link.
      const popup = window.open("about:blank", "_blank");
      if (popup) popup.opener = null;
      try {
        const r = await api.post<{ authorization_url: string }>(`${path}/oauth/start`, claude ? { profile: profile.trim() } : {});
        popup?.location.replace(r.authorization_url);
        return r.authorization_url;
      } catch (e) {
        popup?.close();
        throw e;
      }
    },
  });
  return (
          <FormDialog
            form={form}
            trigger={
              <Button size="sm">
                <Link2 data-icon="inline-start" />
                {claude ? t("providers.linkClaude") : t("providers.linkChatGPT")}
              </Button>
            }
            open={open}
            onOpenChange={(next) => {
              if (next) {
                setProfile("");
                form.reset({ label: "", callback: "" });
                start.reset();
              }
              setOpen(next);
            }}
            title={claude ? t("providers.linkClaude") : t("providers.linkChatGPT")}
            submitLabel={t("providers.completeAuthorization")}
            done={t("common.done")}
            onSubmit={(v) => api.post(`${path}/oauth/complete`, v)}
          >
            <div className="flex flex-wrap items-center gap-3">
              {claude && <label className="grid w-full gap-2 text-sm">
                Claude User Profile ID
                <Input placeholder="uprof_…" value={profile} disabled={start.isPending} onChange={e => { setProfile(e.target.value); start.reset(); form.setValue("callback", ""); }} />
              </label>}
              <Button type="button" variant="outline" disabled={start.isPending || (claude && !profile.trim().startsWith("uprof_"))} onClick={() => { form.setValue("callback", ""); start.mutate(); }}>
                {start.isPending && <Spinner />}
                {start.data ? t("providers.newLink") : t("providers.makeLink")}
              </Button>
              {start.data && (
                <a className="inline-flex items-center gap-1 text-sm text-link hover:underline" href={start.data} target="_blank" rel="noreferrer">
                  {t("providers.openAuthorization")}
                  <ExternalLink className="size-3.5" />
                </a>
              )}
            </div>
            <ErrorAlert error={start.error} />
            <FormField control={form.control} name="label" label={t("providers.accountLabel")}>
              {(field) => <Input {...field} />}
            </FormField>
            <FormField control={form.control} name="callback" label={t("providers.callbackURL")} description={claude ? t("providers.claudeCallback") : t("providers.callbackHint")}>
              {(field) => <Textarea {...field} autoComplete="off" spellCheck={false} className="font-mono text-[13px]" />}
            </FormField>
          </FormDialog>
  );
}

const credentialSchema = z.object({ label: required, secret: z.string(), weight: whole(), max_concurrency: whole() });
const secretSchema = z.object({ secret: required });

// Credentials is a provider's credential pool.
function Credentials({ provider, path }: { provider: Provider; path: string }) {
  const { t } = useTranslation();
  const claude = provider.preset === "claude-oauth";
  const linked = claude || provider.preset === "chatgpt-plan";
  const base = `${path}/credentials`;
  const [adding, setAdding] = useState(false);
  const [rotating, setRotating] = useState<Credential | null>(null);
  const [removing, setRemoving] = useState<Credential | null>(null);
  const update = useMutation({ mutationFn: ({ c, patch }: { c: Credential; patch: Record<string, unknown> }) => api.patch(`${base}/${enc(c.label)}`, patch) });
  const save = (c: Credential, patch: Record<string, unknown>) => update.mutateAsync({ c, patch });
  const addForm = useForm({ resolver: zodResolver(credentialSchema), defaultValues: { label: "", secret: "", weight: "", max_concurrency: "" } });
  const secretForm = useForm({ resolver: zodResolver(secretSchema), defaultValues: { secret: "" } });
  const col = columns<Credential>();
  const cols = col.columns([
    col.accessor("label", {
      header: t("providers.label"),
      cell: ({ row: { original: c } }) => (
        <span className="flex flex-col items-start gap-1">
          <span className="font-medium whitespace-nowrap">{c.label}</span>
          {c.disabled && (
            <Badge variant="destructive" className="sm:hidden">
              {c.disabled_by === "auto" ? t("providers.refused") : t("common.off")}
            </Badge>
          )}
        </span>
      ),
    }),
    col.display({ id: "weight", header: t("providers.weight"), cell: ({ row: { original: c } }) => <InlineNumber label={t("providers.weight")} value={c.weight ?? 0} save={(weight) => save(c, { weight })} /> }),
    col.display({ id: "concurrency", header: t("common.concurrency"), cell: ({ row: { original: c } }) => <InlineNumber label={t("common.concurrencyLimit")} value={c.max_concurrency} save={(max_concurrency) => save(c, { max_concurrency })} /> }),
    col.display({
      id: "state",
      header: t("common.state"),
      meta: { className: "max-sm:hidden" },
      cell: ({ row: { original: c } }) =>
        c.disabled ? (
          <span className="flex flex-wrap items-center gap-2">
            <Badge variant="destructive">{c.disabled_by === "auto" ? t("providers.refused") : t("common.off")}</Badge>
            <span className="text-xs text-muted-foreground">{c.disabled_reason}</span>
          </span>
        ) : (
          <span className="text-muted-foreground">{t("common.on")}</span>
        ),
    }),
    col.display({
      id: "actions",
      header: () => <span className="sr-only">{t("common.actions")}</span>,
      meta: { align: "right" },
      cell: ({ row: { original: c } }) => (
        <DropdownMenu>
          <DropdownMenuTrigger render={<Button size="icon-sm" variant="ghost" aria-label={t("providers.credentialActions", { label: c.label })} />}>
            <Ellipsis />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-44">
            <DropdownMenuGroup>
              <DropdownMenuItem onClick={() => void save(c, { disabled: !c.disabled })}>
                {c.disabled ? <Power /> : <Ban />}
                {c.disabled ? t("common.turnOn") : t("common.turnOff")}
              </DropdownMenuItem>
              {!linked && (
                <DropdownMenuItem
                  onClick={() => {
                    secretForm.reset({ secret: "" });
                    setRotating(c);
                  }}
                >
                  <KeyRound />
                  {t("providers.replaceSecret")}
                </DropdownMenuItem>
              )}
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              <DropdownMenuItem variant="destructive" onClick={() => setRemoving(c)}>
                <Trash2 />
                {t("common.remove")}
              </DropdownMenuItem>
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      ),
    }),
  ]);
  return (
    <Section
      title={claude ? t("providers.claudeAccount") : linked ? t("providers.chatGPTAccount") : t("providers.pool")}
      description={claude ? t("providers.claudeNote") : linked ? t("providers.poolChatGPT") : t("providers.poolNote")}
      action={
        linked ? (
          <BrowserLink path={path} claude={claude} />
        ) : (
          <FormDialog
            form={addForm}
            trigger={
              <Button size="sm" variant="outline">
                <Plus data-icon="inline-start" />
                {t("providers.addCredential")}
              </Button>
            }
            open={adding}
            onOpenChange={(next) => {
              if (next) addForm.reset();
              setAdding(next);
            }}
            title={t("providers.addCredential")}
            submitLabel={t("common.add")}
            done={t("providers.credentialAdded")}
            onSubmit={(v) => api.post(base, { label: v.label, secret: v.secret, ...(v.weight !== undefined ? { weight: v.weight } : {}), max_concurrency: v.max_concurrency ?? 0 })}
          >
            <FormField control={addForm.control} name="label" label={t("providers.label")}>
              {(field) => <Input {...field} placeholder="team-b" />}
            </FormField>
            <FormField control={addForm.control} name="secret" label={t("providers.secret")}>
              {(field) => <Input {...field} type="password" autoComplete="off" />}
            </FormField>
            <FormField control={addForm.control} name="weight" label={t("providers.weight")} description={t("providers.weightHint")}>
              {(field) => <Input {...field} inputMode="numeric" />}
            </FormField>
            <FormField control={addForm.control} name="max_concurrency" label={t("common.concurrency")} description={t("providers.concurrencyHint")}>
              {(field) => <Input {...field} inputMode="numeric" placeholder="0" />}
            </FormField>
          </FormDialog>
        )
      }
    >
      <Card className="py-0">
        <DataTable columns={cols} rowId={(c) => c.id} data={provider.credentials ?? []} empty={linked ? t("providers.noAccounts") : t("providers.noCredentials")} />
      </Card>
      <FormDialog
        form={secretForm}
        open={rotating !== null}
        onOpenChange={(next) => !next && setRotating(null)}
        title={t("providers.replaceSecretOf", { label: rotating?.label ?? "" })}
        description={t("providers.replaceSecretNote")}
        onSubmit={(v) => api.patch(`${base}/${enc(rotating?.label ?? "")}`, v)}
      >
        <FormField control={secretForm.control} name="secret" label={t("providers.newSecret")}>
          {(field) => <Input {...field} type="password" autoComplete="off" />}
        </FormField>
      </FormDialog>
      <ConfirmDialog
        open={removing !== null}
        onOpenChange={(next) => !next && setRemoving(null)}
        description={t("providers.removeCredential", { label: removing?.label ?? "" })}
        confirmLabel={t("common.remove")}
        onConfirm={() => api.del(`${base}/${enc(removing?.label ?? "")}`)}
      />
    </Section>
  );
}

// Quotas is what the provider says is left of each credential's
// allowance.
function Quotas({ path, quotas }: { path: string; quotas: Quota[] }) {
  const { t } = useTranslation();
  const refresh = useMutation({ mutationFn: () => api.post(`${path}/quota/refresh`) });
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
                <span className="truncate font-medium">{q.credential}</span>
                {q.error ? <Badge variant="destructive">{t("overview.readFailed")}</Badge> : q.exhausted ? <Badge variant="destructive">{t("common.spent")}</Badge> : <Badge variant="success">{t("providers.available")}</Badge>}
              </div>
              {q.error && <p className="line-clamp-3 text-xs break-words text-destructive">{q.error}</p>}
              {(q.windows ?? []).map((w) => (
                <Meter key={w.name} value={w.used} max={w.limit}>
                  <MeterLabel>
                    <span>{w.name}</span>
                    <span>{w.resets_at ? t("providers.renews", { when: relative(w.resets_at) }) : ""}</span>
                  </MeterLabel>
                </Meter>
              ))}
              {q.balance !== undefined && <span className="text-sm tabular-nums">{t("providers.balance", { value: `${q.balance.toLocaleString()} ${q.currency ?? ""}`.trim() })}</span>}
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

interface ProbeResult {
  dialect: string;
  url: string;
  ok: boolean;
  status?: number;
  latency_ms: number;
  error?: string;
  output?: string;
}

const testSchema = z.object({ model: required, credential: z.string() });

// TestPanel sends a small request through each of the provider's APIs.
function TestPanel({ path, credentials }: { path: string; credentials: Credential[] }) {
  const { t } = useTranslation();
  const form = useForm({ resolver: zodResolver(testSchema), defaultValues: { model: "", credential: "" } });
  const test = useMutation({ meta: { inline: true }, mutationFn: (v: z.output<typeof testSchema>) => api.post<{ results: ProbeResult[] }>(`${path}/test`, v).then((r) => r.results) });
  return (
    <Section title={t("providers.test")} description={t("providers.testNote")}>
        <form noValidate className="flex flex-wrap items-start gap-3" onSubmit={form.handleSubmit((v) => test.mutate(v))}>
          <FormField control={form.control} name="model" label={t("common.model")} className="min-w-56 flex-1">
            {(field) => <Input {...field} placeholder="claude-sonnet-4-5" />}
          </FormField>
          {credentials.length > 1 && (
            <FormField control={form.control} name="credential" label={t("providers.credential")} className="w-48">
              {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={[{ value: "", label: t("providers.any") }, ...credentials.map((c) => ({ value: c.label, label: c.label }))]} />}
            </FormField>
          )}
          <Button type="submit" variant="outline" className="sm:mt-[1.375rem]" disabled={test.isPending}>
            {test.isPending ? <Spinner data-icon="inline-start" /> : <FlaskConical data-icon="inline-start" />}
            {test.isPending ? t("providers.testing") : t("providers.sendTest")}
          </Button>
        </form>
        <ErrorAlert error={test.error} />
        {test.data && (
          <ul className="divide-y rounded-lg border bg-card">
            {test.data.map((r) => (
              <li key={r.dialect + r.url} className="flex flex-col gap-1 px-4 py-2.5 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant={r.ok ? "success" : "destructive"}>{r.ok ? "OK" : r.status || t("common.failed")}</Badge>
                  <span>{r.dialect}</span>
                  <span className="text-muted-foreground tabular-nums">{r.latency_ms} ms</span>
                </div>
                {(r.output || r.error) && <p className={r.ok ? "text-muted-foreground" : "text-destructive"}>{r.output || r.error}</p>}
              </li>
            ))}
          </ul>
        )}
    </Section>
  );
}

// webSearch is how a provider serves requests that ask to search: its own
// setting, else its preset's adapters; undefined when it cannot search.
function webSearch(p: Provider, preset?: Record<string, string>): { mode: "native" | "off" | "reject"; adapter: string } | undefined {
  const adapter = p.web_search?.adapter || Object.values(preset ?? {}).join(", ");
  const mode = p.web_search?.mode || (adapter ? "native" : undefined);
  return mode ? { mode, adapter: mode === "native" ? adapter : "" } : undefined;
}

const settingsSchema = z.object({ settings: json });

// editable is what EditProvider edits: the settings with no form of
// their own.
const editable = (p: Provider) =>
  JSON.stringify(
    {
      endpoints: p.endpoints ?? {},
      headers: p.headers ?? {},
      options: p.options ?? {},
      proxy: p.proxy ?? "",
      no_probe: p.no_probe ?? false,
      quota: p.quota ?? null,
      rewrite: p.rewrite ?? [],
      web_search: p.web_search ?? null,
    },
    null,
    2,
  );

// EditProvider edits a provider's endpoints, headers, options, proxy,
// quota source, rewrite rules and web search setting as JSON. Each member sent replaces the
// stored one whole.
function EditProvider({ provider, path }: { provider: Provider; path: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(settingsSchema), defaultValues: { settings: editable(provider) } });
  return (
    <FormDialog
      form={form}
      trigger={
        <Button variant="outline">
          <Pencil />
          {t("providers.editSettings")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset({ settings: editable(provider) });
        setOpen(next);
      }}
      wide
      title={t("providers.editSettingsTitle")}
      description={t("providers.editSettingsNote")}
      onSubmit={(v) => api.patch(path, v.settings)}
    >
      <FormField control={form.control} name="settings" label={t("providers.settings")}>
        {(field) => <Textarea {...field} spellCheck={false} className="min-h-80 font-mono text-[13px]" />}
      </FormField>
    </FormDialog>
  );
}
