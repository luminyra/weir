import { ErrorAlert } from "@luminyra/console/error-alert";
import { Segmented } from "@luminyra/console/segmented";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button } from "@luminyra/console/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "@luminyra/console/ui/dialog";
import { Input } from "@luminyra/console/ui/input";
import { Spinner } from "@luminyra/console/ui/spinner";
import { Switch } from "@luminyra/console/ui/switch";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import { FlaskConical, Pencil, Plus, X } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { KVEditor } from "@/components/kv-editor";
import { ProxyPicker, proxyBody, type ProxyChoice } from "@/components/proxy-picker";
import { RewriteEditor } from "@/components/rewrite-editor";
import { api, type Preset, type Provider } from "@/lib/api";
import { fromRows, type KV, row, toRows } from "@/lib/kv";
import { presetsQuery } from "@/lib/queries";
import { blankWindow, fromQuotaDraft, type QuotaDraft, type QuotaErrors, quotaKinds, toQuotaDraft, validateQuota, type WindowDraft } from "@/lib/quota";
import { dialects, rules, toDraft, type RuleDraft, validateRules } from "@/lib/rewrite";
import { proxy as proxySchema } from "@/lib/schemas";

import { signsIn } from "./sign-in";

const tabs = ["connection", "rewrite", "quota", "search"] as const;
type Tab = (typeof tabs)[number];

interface Draft {
  name: string;
  preset: string;
  endpoints: KV[];
  headers: KV[];
  options: KV[];
  proxy: ProxyChoice;
  probe: boolean;
  rewrite: RuleDraft[];
  quota: QuotaDraft;
  searchMode: "" | "native" | "off" | "reject";
  searchAdapter: string;
  searchOptions: KV[];
}

const draftOf = (p: Provider): Draft => ({
  name: p.name,
  preset: p.preset ?? "",
  endpoints: toRows(p.endpoints),
  headers: toRows(p.headers),
  options: toRows(p.options),
  proxy: { id: p.proxy_id ?? "", url: p.proxy ?? "" },
  probe: !p.no_probe,
  rewrite: (p.rewrite ?? []).map(toDraft),
  quota: toQuotaDraft(p.quota),
  searchMode: p.web_search?.mode ?? "",
  searchAdapter: p.web_search?.adapter ?? "",
  searchOptions: toRows(p.web_search?.options as Record<string, unknown>, true),
});

// body is the PATCH of the settings: each member replaces the stored one.
function body(d: Draft, p: Provider): Record<string, unknown> {
  const search = { ...(d.searchMode ? { mode: d.searchMode } : {}), ...(d.searchAdapter.trim() ? { adapter: d.searchAdapter.trim() } : {}), ...(d.searchOptions.length ? { options: fromRows(d.searchOptions, true) } : {}) };
  return {
    ...(d.name.trim() !== p.name ? { name: d.name.trim() } : {}),
    ...(d.preset !== (p.preset ?? "") ? { preset: d.preset } : {}),
    endpoints: fromRows(d.endpoints),
    headers: fromRows(d.headers),
    options: fromRows(d.options),
    ...proxyBody(d.proxy),
    no_probe: !d.probe,
    rewrite: rules(d.rewrite),
    quota: fromQuotaDraft(d.quota),
    web_search: Object.keys(search).length ? search : null,
  };
}

// ProviderSettings edits a provider's connection, request rules, quota
// source and web search in forms, one tab each, and saves them together.
export function ProviderSettings({ provider, path, preset, initialTab = "connection", trigger, onTest }: { provider: Provider; path: string; preset?: Preset; initialTab?: Tab; trigger?: React.ReactElement; onTest?: () => void }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const presets = useQuery(presetsQuery);
  const [open, setOpen] = useState(false);
  const [tab, setTab] = useState<Tab>(initialTab);
  const [d, setD] = useState<Draft>(() => draftOf(provider));
  const set = (patch: Partial<Draft>) => setD((x) => ({ ...x, ...patch }));
  const proxyError = d.proxy.id || proxySchema.safeParse(d.proxy.url).success ? undefined : t("forms.proxy");
  const nameError = d.name.trim() ? undefined : t("forms.required");
  const ruleErrors = validateRules(d.rewrite);
  const quotaErrors = validateQuota(d.quota);
  const invalid: Record<Tab, boolean> = { connection: !!proxyError || !!nameError, rewrite: Object.keys(ruleErrors).length > 0, quota: Object.keys(quotaErrors).length > 0, search: false };
  const save = useMutation({
    meta: { inline: true },
    mutationFn: (andTest: boolean) => api.patch<Provider>(path, body(d, provider)).then((p) => ({ p, andTest })),
    onSuccess: ({ p, andTest }) => {
      toast.success(t("common.saved"));
      setOpen(false);
      // A new name is a new address; a test asked for runs once the
      // provider's new settings are read back.
      if (p.name !== provider.name) void navigate({ to: "/providers/$name", params: { name: p.name }, search: andTest ? { test: 1 } : {}, replace: true });
      else if (andTest) onTest?.();
    },
  });
  const counts: Record<Tab, number> = { connection: 0, rewrite: rules(d.rewrite).length, quota: d.quota.kind && d.quota.kind !== "off" ? 1 : 0, search: d.searchMode ? 1 : 0 };
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (next) {
          setD(draftOf(provider));
          setTab(initialTab);
          save.reset();
        }
        setOpen(next);
      }}
    >
      <DialogTrigger
        render={
          trigger ?? (
            <Button variant="outline">
              <Pencil />
              {t("providers.editSettings")}
            </Button>
          )
        }
      />
      <DialogContent className="h-[min(44rem,90svh)] grid-rows-[auto_auto_minmax(0,1fr)_auto_auto] sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>{t("providers.settingsOf", { name: provider.name })}</DialogTitle>
          <DialogDescription>{t("providers.settingsNote")}</DialogDescription>
        </DialogHeader>
        <Segmented
          label={t("providers.editSettings")}
          value={tab}
          onChange={setTab}
          items={tabs.map((k) => ({ value: k, label: <span className="flex items-center gap-1.5">{t(`providers.tabs.${k}`)}{counts[k] > 0 && <span className="rounded-full bg-primary px-1.5 text-[11px] font-semibold text-primary-foreground tabular-nums">{counts[k]}</span>}{invalid[k] && (<><span aria-hidden="true" className="size-1.5 rounded-full bg-destructive" /><span className="sr-only">{t("providers.tabInvalid")}</span></>)}</span> }))}
        />
        <div className="-mx-6 overflow-y-auto px-6 py-1">
          {tab === "connection" && (
            <div className="flex flex-col gap-5">
              <div className="grid gap-4 sm:grid-cols-2">
                <Block title={t("common.name")} hint={t("providers.renameHint")}>
                  <Input value={d.name} aria-invalid={!!nameError} onChange={(e) => set({ name: e.target.value })} />
                  {nameError && <p className="text-sm text-destructive">{nameError}</p>}
                </Block>
                <Block title={t("providers.preset")} hint={t("providers.presetHint")}>
                  <SelectDropdown
                    value={d.preset}
                    onChange={(v) => set({ preset: v })}
                    disabled={signsIn(provider.preset)}
                    items={[{ value: "", label: t("providers.customEndpoint") }, ...(presets.data ?? []).filter((x) => !signsIn(x.id) || x.id === provider.preset).map((x) => ({ value: x.id, label: x.name }))]}
                  />
                </Block>
              </div>
              <Block title={t("providers.endpoints")} hint={preset ? t("providers.endpointsPresetHint", { preset: preset.name }) : t("providers.endpointsHint")}>
                {preset && Object.keys(preset.endpoints).length > 0 && (
                  <ul className="mb-1 flex flex-col gap-1 text-xs text-muted-foreground">
                    {Object.entries(preset.endpoints).map(([k, u]) => (
                      <li key={k}>
                        <span className="font-mono">{k}</span> · <span className="font-mono">{u}</span>
                        {!d.endpoints.some((e) => e.key === k) && (
                          <button type="button" className="ml-2 text-link hover:underline" onClick={() => set({ endpoints: [...d.endpoints, row(k, u)] })}>
                            {t("providers.override")}
                          </button>
                        )}
                      </li>
                    ))}
                  </ul>
                )}
                <EndpointRows rows={d.endpoints} onChange={(endpoints) => set({ endpoints })} />
              </Block>
              <Block title={t("providers.proxy")} hint={t("providers.proxyHint")}>
                <ProxyPicker value={d.proxy} invalid={!!proxyError} onChange={(proxy) => set({ proxy })} />
                {proxyError && <p className="text-sm text-destructive">{proxyError}</p>}
              </Block>
              {(preset?.options?.length ?? 0) > 0 || d.options.length > 0 ? (
                <Block title={t("providers.options")} hint={t("providers.optionsHint")}>
                  <KVEditor rows={d.options} onChange={(options) => set({ options })} keyLabel={t("providers.optionName")} valueLabel={t("rewrite.value")} keyPlaceholder={preset?.options?.join(" / ")} addLabel={t("providers.addOption")} />
                </Block>
              ) : null}
              <Block title={t("providers.headers")} hint={t("providers.headersHint")}>
                <KVEditor rows={d.headers} onChange={(headers) => set({ headers })} keyLabel={t("rewrite.header")} valueLabel={t("rewrite.value")} keyPlaceholder="HTTP-Referer" addLabel={t("rewrite.addHeader")} />
              </Block>
              <label className="flex items-start justify-between gap-4 rounded-xl border p-4">
                <span>
                  <span className="block text-sm font-medium">{t("providers.probe")}</span>
                  <span className="block text-xs text-muted-foreground">{t("providers.probeHint")}</span>
                </span>
                <Switch checked={d.probe} onCheckedChange={(probe) => set({ probe })} />
              </label>
            </div>
          )}
          {tab === "rewrite" && (
            <div className="flex flex-col gap-3">
              <p className="text-sm text-muted-foreground">{t("rewrite.providerNote")}</p>
              <RewriteEditor value={d.rewrite} errors={ruleErrors} onChange={(rewrite) => set({ rewrite })} />
            </div>
          )}
          {tab === "quota" && <QuotaEditor value={d.quota} errors={quotaErrors} preset={preset} onChange={(quota) => set({ quota })} />}
          {tab === "search" && (
            <div className="flex flex-col gap-5">
              <Block title={t("providers.searchMode")} hint={preset?.web_search ? t("providers.searchPreset", { adapter: Object.values(preset.web_search).join(", ") }) : t("providers.searchNoPreset")}>
                <div className="grid gap-2 sm:grid-cols-4">
                  {(["", "native", "off", "reject"] as const).map((m) => (
                    <Choice key={m} on={d.searchMode === m} onClick={() => set({ searchMode: m })} title={m ? t(`providers.webSearchMode.${m}`) : t("providers.searchDefault")} hint={t(`providers.searchHints.${m || "default"}`)} />
                  ))}
                </div>
              </Block>
              <Block title={t("providers.searchAdapter")} hint={t("providers.searchAdapterHint")}>
                <SelectDropdown
                  value={d.searchAdapter}
                  onChange={(searchAdapter) => set({ searchAdapter })}
                  items={[{ value: "", label: t("providers.searchAdapterPreset") }, ...["responses", "openai", "anthropic", "ark", "xai", "zhipu", "spark", "dashscope", "tokenhub", "qianfan", "kimi", "kimi-search", "deepseek"].map((a) => ({ value: a, label: a }))]}
                />
              </Block>
              <Block title={t("providers.searchOptions")} hint={t("providers.searchOptionsHint")}>
                <KVEditor rows={d.searchOptions} onChange={(searchOptions) => set({ searchOptions })} keyLabel={t("providers.optionName")} valueLabel={t("rewrite.value")} keyPlaceholder="search_context_size" valuePlaceholder="high" addLabel={t("providers.addOption")} />
              </Block>
            </div>
          )}
        </div>
        <ErrorAlert error={save.error} />
        <DialogFooter>
          <DialogClose render={<Button variant="ghost" />}>{t("common.cancel")}</DialogClose>
          {!signsIn(provider.preset) && onTest && (
            <Button variant="outline" disabled={save.isPending || Object.values(invalid).some(Boolean)} onClick={() => save.mutate(true)}>
              <FlaskConical />
              {t("providers.saveAndTest")}
            </Button>
          )}
          <Button disabled={save.isPending || Object.values(invalid).some(Boolean)} onClick={() => save.mutate(false)}>
            {save.isPending && <Spinner />}
            {t("common.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function EndpointRows({ rows, onChange }: { rows: KV[]; onChange: (rows: KV[]) => void }) {
  const { t } = useTranslation();
  const set = (i: number, patch: Partial<KV>) => onChange(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  return (
    <div className="flex flex-col gap-2">
      {rows.map((r, i) => (
        <div key={r.id ?? i} className="grid grid-cols-[9rem_minmax(0,1fr)_2.5rem] gap-2">
          <SelectDropdown aria-label={t("providers.api")} value={r.key} onChange={(key) => set(i, { key })} items={dialects.map((x) => ({ value: x, label: x }))} />
          <Input aria-label={t("providers.baseURL")} value={r.value} placeholder="https://example.com/v1" type="url" spellCheck={false} className="font-mono text-[13px]" onChange={(e) => set(i, { value: e.target.value })} />
          <Button type="button" variant="ghost" size="icon" aria-label={t("common.remove")} onClick={() => onChange(rows.filter((_, j) => j !== i))}>
            <X />
          </Button>
        </div>
      ))}
      <div>
        <Button type="button" size="sm" variant="outline" onClick={() => onChange([...rows, row(dialects.find((x) => !rows.some((r) => r.key === x)) ?? "openai")])}>
          <Plus />
          {t("providers.addEndpoint")}
        </Button>
      </div>
    </div>
  );
}

function QuotaEditor({ value: q, errors, preset, onChange }: { value: QuotaDraft; errors: QuotaErrors; preset?: Preset; onChange: (q: QuotaDraft) => void }) {
  const { t } = useTranslation();
  const set = (patch: Partial<QuotaDraft>) => onChange({ ...q, ...patch });
  const setWindow = (i: number, patch: Partial<WindowDraft>) => set({ windows: q.windows.map((w, j) => (j === i ? { ...w, ...patch } : w)) });
  const reading = q.kind !== "" && q.kind !== "off";
  return (
    <div className="flex flex-col gap-5">
      <Block title={t("quota.reader")} hint={t("quota.readerHint")}>
        <SelectDropdown
          value={q.kind}
          onChange={(kind) => set({ kind: kind as QuotaDraft["kind"] })}
          items={quotaKinds.map((k) => ({ value: k, label: k === "" ? (preset?.quota ? t("quota.presetReader", { kind: preset.quota }) : t("quota.presetNone")) : t(`quota.kinds.${k}`, { defaultValue: k }) }))}
        />
      </Block>
      {reading && (
        <>
          <Block title={t("quota.url")} hint={q.kind === "json" ? t("quota.urlRequired") : t("quota.urlHint")}>
            <Input value={q.url} placeholder="https://relay.example.com/v1/usage" type="url" spellCheck={false} className="font-mono text-[13px]" onChange={(e) => set({ url: e.target.value })} />
          </Block>
          {q.kind === "json" && (
            <>
              <Block title={t("quota.auth")}>
                <SelectDropdown value={q.auth} onChange={(auth) => set({ auth: auth as QuotaDraft["auth"] })} items={[{ value: "", label: "Bearer" }, { value: "x-api-key", label: "x-api-key" }, { value: "none", label: t("quota.noAuth") }]} />
              </Block>
              <div className="grid gap-4 sm:grid-cols-2">
                <Block title={t("quota.balance")} hint={t("quota.pathHint")}>
                  <Input value={q.balance} placeholder="data.balance" spellCheck={false} className="font-mono text-[13px]" onChange={(e) => set({ balance: e.target.value })} />
                </Block>
                <Block title={t("quota.currency")}>
                  <Input value={q.currency} placeholder="USD" onChange={(e) => set({ currency: e.target.value })} />
                </Block>
              </div>
              <Block title={t("quota.windows")} hint={t("quota.windowsHint")}>
                <div className="flex flex-col gap-3">
                  {q.windows.map((w, i) => (
                    <div key={w.id} className="grid gap-2 rounded-xl border p-3 sm:grid-cols-[6rem_7rem_minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)_2.5rem]">
                      <Input aria-label={t("quota.windowName")} value={w.name} placeholder="5h" onChange={(e) => setWindow(i, { name: e.target.value })} />
                      <SelectDropdown aria-label={t("quota.reads")} value={w.by} onChange={(by) => setWindow(i, { by: by as WindowDraft["by"] })} items={[{ value: "used", label: t("quota.used") }, { value: "remaining", label: t("quota.remaining") }]} />
                      <Input aria-label={t("quota.path")} value={w.path} placeholder="usage.used" spellCheck={false} className="font-mono text-[13px]" onChange={(e) => setWindow(i, { path: e.target.value })} />
                      <Input aria-label={t("quota.limit")} value={w.limit} placeholder="usage.limit" spellCheck={false} className="font-mono text-[13px]" onChange={(e) => setWindow(i, { limit: e.target.value })} />
                      <Input aria-label={t("quota.reset")} value={w.reset} placeholder={t("quota.resetPlaceholder")} spellCheck={false} className="font-mono text-[13px]" onChange={(e) => setWindow(i, { reset: e.target.value })} />
                      <Button type="button" variant="ghost" size="icon" aria-label={t("common.remove")} onClick={() => set({ windows: q.windows.filter((_, j) => j !== i) })}>
                        <X />
                      </Button>
                    </div>
                  ))}
                  <div>
                    <Button type="button" size="sm" variant="outline" onClick={() => set({ windows: [...q.windows, blankWindow()] })}>
                      <Plus />
                      {t("quota.addWindow")}
                    </Button>
                  </div>
                </div>
              </Block>
            </>
          )}
          <div className="grid gap-4 sm:grid-cols-2">
            <Block title={t("quota.interval")} hint={t("quota.intervalHint")}>
              <Input value={q.interval} aria-invalid={!!errors.interval} placeholder="10m" spellCheck={false} onChange={(e) => set({ interval: e.target.value })} />
              {errors.interval && <p className="text-sm text-destructive">{t(errors.interval)}</p>}
            </Block>
            <Block title={t("quota.lowBalance")} hint={t("quota.lowBalanceHint")}>
              <Input value={q.lowBalance} aria-invalid={!!errors.lowBalance} inputMode="decimal" placeholder="5" onChange={(e) => set({ lowBalance: e.target.value })} />
              {errors.lowBalance && <p className="text-sm text-destructive">{t(errors.lowBalance)}</p>}
            </Block>
          </div>
        </>
      )}
    </div>
  );
}

function Block({ title, hint, children }: { title: string; hint?: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-2">
      <div>
        <h3 className="text-sm font-medium">{title}</h3>
        {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
      </div>
      {children}
    </section>
  );
}

function Choice({ on, onClick, title, hint }: { on: boolean; onClick: () => void; title: string; hint: string }) {
  return (
    <button type="button" aria-pressed={on} onClick={onClick} className={cn("flex flex-col items-start gap-0.5 rounded-xl border p-3 text-left outline-ring transition-colors focus-visible:outline-2", on ? "border-primary bg-brand-wash/60" : "hover:bg-muted/50")}>
      <span className="text-sm font-medium">{title}</span>
      <span className="text-xs text-muted-foreground">{hint}</span>
    </button>
  );
}
