import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, useNavigate } from "@tanstack/react-router";
import { Ban, ExternalLink, FlaskConical, KeyRound, Link2, Pencil, Plus, Power, RefreshCw, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { BackLink } from "@/components/back-link";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { InlineNumber } from "@/components/inline-number";
import { PageHeader } from "@/components/page-header";
import { SelectDropdown } from "@/components/select-dropdown";
import { When } from "@/components/when";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Meter, MeterLabel } from "@/components/ui/meter";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { api, type Credential, enc, type Provider, type Quota } from "@/lib/api";
import { relative } from "@/lib/format";
import { json, required, whole } from "@/lib/schemas";

const route = getRouteApi("/admin/providers/$name");

// ProviderDetail shows one provider: its endpoints, credential pool,
// quotas and a test request, with its settings and on/off switch.
export function ProviderDetail() {
  const { t } = useTranslation();
  const { name } = route.useParams();
  const navigate = useNavigate();
  const path = `/weir/v1/admin/providers/${enc(name)}`;
  const provider = useQuery({ queryKey: ["provider", name], queryFn: () => api.get<Provider>(path) });
  const quotas = useQuery({ queryKey: ["provider-quota", name], queryFn: () => api.get<{ quotas: Quota[] }>(`${path}/quota`).then((r) => r.quotas ?? []), retry: false });
  const toggle = useMutation({ mutationFn: (disabled: boolean) => api.patch(path, { disabled }) });
  const p = provider.data;
  return (
    <>
      <PageHeader
        title={name}
        description={<BackLink to="/providers">{t("providers.all")}</BackLink>}
        actions={
          p && (
            <>
              <EditProvider provider={p} path={path} />
              <Button variant="outline" disabled={toggle.isPending} onClick={() => toggle.mutate(!p.disabled)}>
                {toggle.isPending ? <Spinner /> : <Power />}
                {p.disabled ? t("common.turnOn") : t("common.turnOff")}
              </Button>
              <ConfirmDialog
                trigger={
                  <Button variant="destructive">
                    <Trash2 />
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
        <div className="flex flex-col gap-4">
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
          <Card>
            <CardHeader>
              <CardTitle>{t("providers.endpoints")}</CardTitle>
            </CardHeader>
            <CardContent>
              <dl className="grid grid-cols-[minmax(0,7rem)_1fr] gap-x-4 gap-y-2 text-sm">
                {Object.entries(p.resolved_endpoints ?? p.endpoints ?? {}).map(([k, u]) => (
                  <div key={k} className="contents">
                    <dt className="text-muted-foreground">{k}</dt>
                    <dd className="min-w-0 font-mono text-[13px] break-all">{u}</dd>
                  </div>
                ))}
                {p.proxy && (
                  <div className="contents">
                    <dt className="text-muted-foreground">{t("providers.proxy")}</dt>
                    <dd className="min-w-0 font-mono text-[13px] break-all">{p.proxy}</dd>
                  </div>
                )}
              </dl>
            </CardContent>
          </Card>
          {p.preset === "chatgpt-plan" && <ChatGPTLink path={path} />}
          {p.preset !== "codex" && <Credentials provider={p} path={path} />}
          {(quotas.data?.length ?? 0) > 0 && <Quotas path={path} quotas={quotas.data ?? []} />}
          {p.preset === "codex" ? (
            <Card>
              <CardHeader>
                <CardTitle>{t("providers.chatGPTSignIn")}</CardTitle>
                <CardDescription>{t("providers.codexTest")}</CardDescription>
              </CardHeader>
            </Card>
          ) : (
            p.preset !== "chatgpt-plan" && <TestPanel path={path} credentials={p.credentials ?? []} />
          )}
        </div>
      )}
    </>
  );
}

const linkSchema = z.object({ label: required, callback: required });

// ChatGPTLink links a ChatGPT account to a chatgpt-plan provider: weir
// makes a sign-in link, and the admin pastes back the loopback URL the
// browser lands on after signing in.
function ChatGPTLink({ path }: { path: string }) {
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
        const r = await api.post<{ authorization_url: string }>(`${path}/oauth/start`);
        popup?.location.replace(r.authorization_url);
        return r.authorization_url;
      } catch (e) {
        popup?.close();
        throw e;
      }
    },
  });
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("providers.chatGPTAccount")}</CardTitle>
        <CardAction>
          <FormDialog
            form={form}
            trigger={
              <Button size="sm">
                <Link2 />
                {t("providers.linkChatGPT")}
              </Button>
            }
            open={open}
            onOpenChange={(next) => {
              if (next) {
                form.reset({ label: "", callback: "" });
                start.reset();
              }
              setOpen(next);
            }}
            title={t("providers.linkChatGPT")}
            submitLabel={t("providers.completeAuthorization")}
            done={t("common.done")}
            onSubmit={(v) => api.post(`${path}/oauth/complete`, v)}
          >
            <div className="flex flex-wrap items-center gap-3">
              <Button type="button" variant="outline" disabled={start.isPending} onClick={() => start.mutate()}>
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
            <FormField control={form.control} name="callback" label={t("providers.callbackURL")} description={t("providers.callbackHint")}>
              {(field) => <Textarea {...field} autoComplete="off" spellCheck={false} className="font-mono text-[13px]" />}
            </FormField>
          </FormDialog>
        </CardAction>
      </CardHeader>
    </Card>
  );
}

const credentialSchema = z.object({ label: required, secret: z.string(), weight: whole(), max_concurrency: whole() });
const secretSchema = z.object({ secret: required });

// Credentials is a provider's credential pool.
function Credentials({ provider, path }: { provider: Provider; path: string }) {
  const { t } = useTranslation();
  const chatGPT = provider.preset === "chatgpt-plan";
  const base = `${path}/credentials`;
  const [adding, setAdding] = useState(false);
  const [rotating, setRotating] = useState<Credential | null>(null);
  const update = useMutation({ mutationFn: ({ c, patch }: { c: Credential; patch: Record<string, unknown> }) => api.patch(`${base}/${enc(c.label)}`, patch) });
  const save = (c: Credential, patch: Record<string, unknown>) => update.mutateAsync({ c, patch });
  const addForm = useForm({ resolver: zodResolver(credentialSchema), defaultValues: { label: "", secret: "", weight: "", max_concurrency: "" } });
  const secretForm = useForm({ resolver: zodResolver(secretSchema), defaultValues: { secret: "" } });
  const col = columns<Credential>();
  const cols = col.columns([
    col.accessor("label", { header: t("providers.label"), cell: ({ getValue }) => <span className="font-medium whitespace-nowrap">{getValue()}</span> }),
    col.display({ id: "weight", header: t("providers.weight"), cell: ({ row: { original: c } }) => <InlineNumber label={t("providers.weight")} value={c.weight ?? 0} save={(weight) => save(c, { weight })} /> }),
    col.display({ id: "concurrency", header: t("common.concurrency"), cell: ({ row: { original: c } }) => <InlineNumber label={t("common.concurrencyLimit")} value={c.max_concurrency} save={(max_concurrency) => save(c, { max_concurrency })} /> }),
    col.display({
      id: "state",
      header: t("common.state"),
      cell: ({ row: { original: c } }) =>
        c.disabled ? (
          <span className="flex flex-wrap items-center gap-2">
            <Badge variant="destructive">{c.disabled_by === "auto" ? t("providers.refused") : t("common.off")}</Badge>
            <span className="text-xs text-muted-foreground">{c.disabled_reason}</span>
          </span>
        ) : (
          <Badge variant="success">{t("common.on")}</Badge>
        ),
    }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: c } }) => (
        <div className="flex justify-end gap-1.5">
          <Button size="sm" variant="outline" onClick={() => save(c, { disabled: !c.disabled })}>
            {c.disabled ? <Power /> : <Ban />}
            {c.disabled ? t("common.turnOn") : t("common.turnOff")}
          </Button>
          {!chatGPT && (
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                secretForm.reset({ secret: "" });
                setRotating(c);
              }}
            >
              <KeyRound />
              {t("providers.replaceSecret")}
            </Button>
          )}
          <ConfirmDialog
            trigger={
              <Button size="sm" variant="destructive">
                <Trash2 />
                {t("common.remove")}
              </Button>
            }
            description={t("providers.removeCredential", { label: c.label })}
            confirmLabel={t("common.remove")}
            onConfirm={() => api.del(`${base}/${enc(c.label)}`)}
          />
        </div>
      ),
    }),
  ]);
  return (
    <Card className="pb-0">
      <CardHeader>
        <CardTitle>{t("providers.pool")}</CardTitle>
        <CardDescription>{chatGPT ? t("providers.poolChatGPT") : t("providers.poolNote")}</CardDescription>
        {!chatGPT && (
          <CardAction>
            <FormDialog
              form={addForm}
              trigger={
                <Button size="sm">
                  <Plus />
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
              done={t("common.done")}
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
          </CardAction>
        )}
      </CardHeader>
      <div className="border-t">
        <DataTable columns={cols} rowId={(c) => c.id} data={provider.credentials ?? []} empty={chatGPT ? t("providers.noAccounts") : t("providers.noCredentials")} />
      </div>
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
    </Card>
  );
}

// Quotas is what the provider says is left of each credential's
// allowance.
function Quotas({ path, quotas }: { path: string; quotas: Quota[] }) {
  const { t } = useTranslation();
  const refresh = useMutation({ mutationFn: () => api.post(`${path}/quota/refresh`) });
  const col = columns<Quota>();
  const cols = col.columns([
    col.accessor((q) => q.credential ?? "", { id: "credential", header: t("providers.credential"), cell: ({ getValue }) => <span className="font-medium">{getValue()}</span> }),
    col.display({
      id: "allowance",
      header: t("providers.allowance"),
      cell: ({ row: { original: q } }) =>
        q.error ? (
          <span className="text-destructive">{q.error}</span>
        ) : (
          <div className="flex flex-col gap-2">
            {(q.windows ?? []).map((w) => (
              <Meter key={w.name} value={w.used} max={w.limit}>
                <MeterLabel>
                  <span>{w.name}</span>
                  <span>{w.resets_at ? t("providers.renews", { when: relative(w.resets_at) }) : ""}</span>
                </MeterLabel>
              </Meter>
            ))}
            {q.balance !== undefined && <span>{t("providers.balance", { value: `${q.balance.toLocaleString()} ${q.currency ?? ""}`.trim() })}</span>}
          </div>
        ),
    }),
    col.display({ id: "state", header: t("common.state"), cell: ({ row: { original: q } }) => (q.exhausted ? <Badge variant="destructive">{t("common.spent")}</Badge> : <Badge variant="success">{t("providers.available")}</Badge>) }),
    col.display({ id: "read", header: t("providers.read"), cell: ({ row: { original: q } }) => <When value={q.read_at} ago /> }),
  ]);
  return (
    <Card className="pb-0">
      <CardHeader>
        <CardTitle>{t("providers.quotas")}</CardTitle>
        <CardAction>
          <Button size="sm" variant="outline" disabled={refresh.isPending} onClick={() => refresh.mutate()}>
            {refresh.isPending ? <Spinner /> : <RefreshCw />}
            {t("providers.readNow")}
          </Button>
        </CardAction>
      </CardHeader>
      <div className="border-t">
        <DataTable columns={cols} rowId={(q) => q.credential_id ?? q.credential ?? ""} data={quotas} />
      </div>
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
    <Card>
      <CardHeader>
        <CardTitle>{t("providers.test")}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <form noValidate className="flex flex-wrap items-start gap-3" onSubmit={form.handleSubmit((v) => test.mutate(v))}>
          <FormField control={form.control} name="model" label={t("common.model")} className="min-w-56 flex-1">
            {(field) => <Input {...field} placeholder="claude-sonnet-4-5" />}
          </FormField>
          {credentials.length > 1 && (
            <FormField control={form.control} name="credential" label={t("providers.credential")} className="w-48">
              {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={[{ value: "", label: t("providers.any") }, ...credentials.map((c) => ({ value: c.label, label: c.label }))]} />}
            </FormField>
          )}
          <Button type="submit" className="sm:mt-[1.375rem]" disabled={test.isPending}>
            {test.isPending ? <Spinner /> : <FlaskConical />}
            {test.isPending ? t("providers.testing") : t("providers.sendTest")}
          </Button>
        </form>
        <ErrorAlert error={test.error} />
        {test.data && (
          <ul className="divide-y rounded-lg border">
            {test.data.map((r) => (
              <li key={r.dialect + r.url} className="flex flex-col gap-1 px-4 py-2.5 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant={r.ok ? "success" : "destructive"}>{r.ok ? "OK" : r.status || t("common.failed")}</Badge>
                  <code className="font-mono text-[13px]">{r.dialect}</code>
                  <span className="text-muted-foreground tabular-nums">{r.latency_ms} ms</span>
                </div>
                {(r.output || r.error) && <p className={r.ok ? "text-muted-foreground" : "text-destructive"}>{r.output || r.error}</p>}
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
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
    },
    null,
    2,
  );

// EditProvider edits a provider's endpoints, headers, options, proxy,
// quota source and rewrite rules as JSON. Each member sent replaces the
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
