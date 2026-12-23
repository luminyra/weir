import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { Ban, Plus, Power } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ComboboxDropdown } from "@/components/combobox-dropdown";
import { CredentialInput } from "@/components/credential-input";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { ProxyPicker } from "@/components/proxy-picker";
import { TrafficCell, useTraffic } from "@/components/traffic";
import { SelectDropdown } from "@/components/select-dropdown";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { api, enc, type Provider } from "@/lib/api";
import { runAll } from "@/lib/bulk";
import { presetsQuery, providersQuery } from "@/lib/queries";
import { dialects as allDialects } from "@/lib/rewrite";
import { proxy, required } from "@/lib/schemas";
import { Advanced } from "@/components/advanced";
import { Labelled, PresetMark } from "@/components/brand";

import { signsIn } from "./sign-in";

// Providers lists the upstream APIs and their credential pools.
const page = getRouteApi("/admin/providers");

export function Providers() {
  const { t } = useTranslation();
  const { create } = page.useSearch();
  const navigate = page.useNavigate();
  const list = useQuery(providersQuery);
  const traffic = useTraffic("provider");
  const bulk = useMutation({ mutationFn: ({ items, disabled }: { items: Provider[]; disabled: boolean }) => runAll(items, (p) => api.patch(`/weir/v1/admin/providers/${enc(p.name)}`, { disabled })) });
  const col = columns<Provider>();
  const cols = col.columns([
    col.accessor("name", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />,
      cell: ({ row }) => (
        <Link to="/providers/$name" params={{ name: row.original.name }} className="group/brand inline-flex items-center gap-3 font-medium text-link hover:underline">
          <PresetMark preset={row.original.preset} size="sm" tile className="group-hover/brand:scale-110" />
          {row.original.name}
        </Link>
      ),
    }),
    col.accessor((p) => p.preset || t("providers.custom"), {
      id: "preset",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("providers.preset")} />,
      meta: { className: "@max-3xl/table:hidden" },
      cell: ({ row, getValue }) => <Labelled mark={<PresetMark preset={row.original.preset} size="xs" />} className="text-muted-foreground">{getValue()}</Labelled>,
    }),
    col.accessor((p) => Object.keys(p.resolved_endpoints ?? p.endpoints ?? {}).join(", "), {
      id: "apis",
      header: t("providers.apis"),
      meta: { className: "@max-[52rem]/table:hidden" },
      cell: ({ getValue }) => <span className="text-muted-foreground">{getValue() || "—"}</span>,
    }),
    col.display({
      id: "credentials",
      header: t("providers.credentials"),
      cell: ({ row }) => {
        const all = row.original.credentials ?? [];
        const on = all.filter((c) => !c.disabled).length;
        return all.length === 0 ? <span className="text-muted-foreground">{t("common.none")}</span> : on === all.length ? all.length : `${on} / ${all.length}`;
      },
    }),
    col.accessor((p) => traffic.of(p.name).requests, {
      id: "traffic",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("traffic.last14")} />,
      cell: ({ row }) => <TrafficCell {...traffic.of(row.original.name)} />,
      meta: { align: "right" },
    }),
    col.display({ id: "state", header: t("common.state"), cell: ({ row }) => <ProviderState p={row.original} /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.providers")} description={t("providers.description")} actions={<CreateProvider autoOpen={create === 1} onOpened={() => void navigate({ search: {}, replace: true })} />} />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(p) => p.id} data={list.data} loading={list.isPending} search={t("common.search")} empty={t("providers.empty")} sorting={[{ id: "name", desc: false }]} bulk={(items, clear) => (
          <>
            <Button size="sm" variant="outline" disabled={bulk.isPending} onClick={() => bulk.mutate({ items, disabled: true }, { onSuccess: clear })}>
              <Ban />
              {t("common.turnOffAll")}
            </Button>
            <Button size="sm" variant="outline" disabled={bulk.isPending} onClick={() => bulk.mutate({ items, disabled: false }, { onSuccess: clear })}>
              <Power />
              {t("common.turnOnAll")}
            </Button>
          </>
        )} />
      </Card>
    </>
  );
}

// ProviderState says whether a provider takes requests: on, off (by an
// admin or by weir), out while its pool proxy is down, with no credential
// on, or with some credentials off.
export function ProviderState({ p }: { p: Provider }) {
  const { t } = useTranslation();
  const creds = p.credentials ?? [];
  if (p.disabled) return <Badge variant="destructive">{p.disabled_by === "auto" ? t("providers.offByWeir") : t("common.off")}</Badge>;
  if (p.proxy_down) return <Badge variant="destructive">{t("providers.proxyDownState")}</Badge>;
  if (creds.length > 0 && creds.every((c) => c.disabled)) return <Badge variant="destructive">{t("providers.allOff")}</Badge>;
  if (creds.some((c) => c.disabled)) return <Badge variant="warning">{t("providers.someOff")}</Badge>;
  return <Badge variant="success">{t("common.on")}</Badge>;
}

const custom = "custom";
// A custom endpoint serves a chat API; rerank and decisions are added in its
// settings.
const dialects = allDialects.filter((d) => d !== "rerank" && d !== "decisions");

const createSchema = z
  .object({
    preset: z.string(),
    name: z.string().trim(),
    dialect: z.string(),
    endpoint: z.string().trim(),
    secret: z.string(),
    options: z.record(z.string(), z.string().trim()),
    proxy,
    proxyId: z.string(),
  })
  .superRefine((v, ctx) => {
    if (v.preset !== custom) return;
    const url = required.safeParse(v.endpoint);
    if (!url.success) ctx.addIssue({ code: "custom", path: ["endpoint"], message: url.error.issues[0].message });
  });

type CreateValues = z.input<typeof createSchema>;

const blank: CreateValues = { preset: "anthropic", name: "", dialect: "openai", endpoint: "", secret: "", options: {}, proxy: "", proxyId: "" };

// CreateProvider adds a provider from a preset, or from a custom
// endpoint, with its first credential.
function CreateProvider({ autoOpen, onOpened }: { autoOpen?: boolean; onOpened?: () => void }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const navigate = useNavigate();
  const presets = useQuery(presetsQuery);
  const form = useForm({ resolver: zodResolver(createSchema), defaultValues: blank });
  // Opened from the search menu or the getting-started list: once for
  // each ?create=1, though onOpened is a new function every render.
  const opened = useRef(false);
  useEffect(() => {
    if (!autoOpen) {
      opened.current = false;
      return;
    }
    if (opened.current) return;
    opened.current = true;
    form.reset(blank);
    setOpen(true);
    onOpened?.();
  }, [autoOpen, onOpened, form]);
  const preset = useWatch({ control: form.control, name: "preset" });
  const chosen = presets.data?.find((p) => p.id === preset);
  const signIn = signsIn(preset);
  return (
    <FormDialog
      form={form}
      trigger={
        <Button>
          <Plus />
          {t("providers.add")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset(blank);
        setOpen(next);
      }}
      title={t("providers.add")}
      submitLabel={t("common.add")}
      done={null}
      onSubmit={async (v) => {
        const body: Record<string, unknown> = { name: v.name || v.preset };
        if (v.preset === custom) body.endpoints = { [v.dialect]: v.endpoint };
        else body.preset = v.preset;
        if (v.secret && !signIn) body.credential = v.secret;
        const opts = Object.fromEntries(Object.entries(v.options).filter(([k, o]) => o && chosen?.options?.includes(k)));
        if (Object.keys(opts).length) body.options = opts;
        if (v.proxyId) body.proxy_id = v.proxyId;
        else if (v.proxy) body.proxy = v.proxy;
        const p = await api.post<Provider>("/weir/v1/admin/providers", body);
        await navigate({ to: "/providers/$name", params: { name: p.name }, search: signIn ? {} : { test: 1 } });
      }}
    >
      <FormField control={form.control} name="preset" label={t("providers.preset")}>
        {(field) => (
          <ComboboxDropdown
            id={field.id}
            aria-invalid={field["aria-invalid"]}
            value={field.value}
            onChange={(v) => {
              field.onChange(v || custom);
              form.setValue("options", {});
            }}
            items={[...(presets.data ?? []).map((p) => ({ value: p.id, label: p.name, icon: <PresetMark preset={p.id} size="xs" /> })), { value: custom, label: t("providers.customEndpoint"), icon: <PresetMark size="xs" /> }]}
          />
        )}
      </FormField>
      <FormField control={form.control} name="name" label={t("common.name")} description={t("providers.nameHint")}>
        {(field) => <Input {...field} placeholder={preset === custom ? "my-relay" : preset} />}
      </FormField>
      {preset === custom && (
        <div className="grid gap-4 sm:grid-cols-[10rem_1fr]">
          <FormField control={form.control} name="dialect" label={t("providers.api")}>
            {(field) => <SelectDropdown id={field.id} items={dialects.map((d) => ({ value: d, label: d }))} value={field.value} onChange={field.onChange} />}
          </FormField>
          <FormField control={form.control} name="endpoint" label={t("providers.baseURL")}>
            {(field) => <Input {...field} type="url" placeholder="https://example.com/v1" />}
          </FormField>
        </div>
      )}
      {(chosen?.options ?? []).map((o) => (
        <FormField key={`${preset}.${o}`} control={form.control} name={`options.${o}`} label={t(`providers.optionNames.${o}`, { defaultValue: o })} description={t(`providers.optionHints.${o}`, { defaultValue: "" }) || undefined}>
          {(field) => <Input {...field} value={field.value ?? ""} />}
        </FormField>
      ))}
      {signIn ? (
        <p className="text-sm text-muted-foreground">{preset === "codex" ? t("providers.codexNote") : preset === "claude-oauth" ? t("providers.claudeNote") : preset === "grok-oauth" ? t("providers.grokNote") : t("providers.chatGPTNote")}</p>
      ) : (
        <FormField control={form.control} name="secret" label={t("providers.credential")} description={chosen?.platform ? t("providers.platformHint") : t("providers.secretHint")}>
          {(field) => <CredentialInput platform={chosen?.platform} id={field.id} value={field.value} onChange={field.onChange} invalid={field["aria-invalid"]} />}
        </FormField>
      )}
      {preset === "anthropic" && (
        <a className="text-sm text-link underline-offset-4 hover:underline" href="https://console.anthropic.com/settings/keys" target="_blank" rel="noreferrer">
          {t("providers.anthropicConsole")}
        </a>
      )}
      <Advanced invalid={!!form.formState.errors.proxy} summary={t("providers.proxy")}>
        <FormField control={form.control} name="proxy" label={t("providers.proxy")} description={t("providers.proxyHint")}>
          {(field) => (
            <ProxyPicker
              id={field.id}
              invalid={field["aria-invalid"]}
              value={{ id: form.getValues("proxyId"), url: field.value }}
              onChange={(c) => {
                form.setValue("proxyId", c.id);
                field.onChange(c.url);
              }}
            />
          )}
        </FormField>
      </Advanced>
    </FormDialog>
  );
}
