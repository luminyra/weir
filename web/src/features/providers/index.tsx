import { zodResolver } from "@hookform/resolvers/zod";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ComboboxDropdown } from "@/components/combobox-dropdown";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { TrafficCell, useTraffic } from "@/components/traffic";
import { SelectDropdown } from "@/components/select-dropdown";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { api, type Provider } from "@/lib/api";
import { presetsQuery, providersQuery } from "@/lib/queries";
import { required } from "@/lib/schemas";

// Providers lists the upstream APIs and their credential pools.
export function Providers() {
  const { t } = useTranslation();
  const list = useQuery(providersQuery);
  const traffic = useTraffic("provider");
  const col = columns<Provider>();
  const cols = col.columns([
    col.accessor("name", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />,
      cell: ({ row }) => (
        <Link to="/providers/$name" params={{ name: row.original.name }} className="font-medium text-link hover:underline">
          {row.original.name}
        </Link>
      ),
    }),
    col.accessor((p) => p.preset || t("providers.custom"), {
      id: "preset",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("providers.preset")} />,
      cell: ({ getValue }) => <span className="text-muted-foreground">{getValue()}</span>,
    }),
    col.accessor((p) => Object.keys(p.resolved_endpoints ?? p.endpoints ?? {}).join(", "), {
      id: "apis",
      header: t("providers.apis"),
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
      <PageHeader title={t("nav.pages.providers")} description={t("providers.description")} actions={<CreateProvider />} />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(p) => p.id} data={list.data} loading={list.isPending} search={t("common.search")} empty={t("providers.empty")} sorting={[{ id: "name", desc: false }]} />
      </Card>
    </>
  );
}

// ProviderState says whether a provider takes requests: on, off (by an
// admin or by weir), with no credential on, or with some credentials off.
export function ProviderState({ p }: { p: Provider }) {
  const { t } = useTranslation();
  const creds = p.credentials ?? [];
  if (p.disabled) return <Badge variant="destructive">{p.disabled_by === "auto" ? t("providers.offByWeir") : t("common.off")}</Badge>;
  if (creds.length > 0 && creds.every((c) => c.disabled)) return <Badge variant="destructive">{t("providers.allOff")}</Badge>;
  if (creds.some((c) => c.disabled)) return <Badge variant="warning">{t("providers.someOff")}</Badge>;
  return <Badge variant="success">{t("common.on")}</Badge>;
}

const custom = "custom";
const dialects = ["openai", "responses", "anthropic", "gemini"];

const createSchema = z
  .object({
    preset: z.string(),
    name: z.string().trim(),
    dialect: z.string(),
    endpoint: z.string().trim(),
    secret: z.string(),
    options: z.record(z.string(), z.string().trim()),
  })
  .superRefine((v, ctx) => {
    if (v.preset !== custom) return;
    const url = required.safeParse(v.endpoint);
    if (!url.success) ctx.addIssue({ code: "custom", path: ["endpoint"], message: url.error.issues[0].message });
  });

type CreateValues = z.input<typeof createSchema>;

const blank: CreateValues = { preset: "anthropic", name: "", dialect: "openai", endpoint: "", secret: "", options: {} };

// CreateProvider adds a provider from a preset, or from a custom
// endpoint, with its first credential.
function CreateProvider() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const navigate = useNavigate();
  const presets = useQuery(presetsQuery);
  const form = useForm({ resolver: zodResolver(createSchema), defaultValues: blank });
  const preset = useWatch({ control: form.control, name: "preset" });
  const chosen = presets.data?.find((p) => p.id === preset);
  const signIn = preset === "codex" || preset === "chatgpt-plan" || preset === "claude-oauth";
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
        const p = await api.post<Provider>("/weir/v1/admin/providers", body);
        await navigate({ to: "/providers/$name", params: { name: p.name } });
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
            items={[...(presets.data ?? []).map((p) => ({ value: p.id, label: p.name })), { value: custom, label: t("providers.customEndpoint") }]}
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
        <FormField key={`${preset}.${o}`} control={form.control} name={`options.${o}`} label={o}>
          {(field) => <Input {...field} value={field.value ?? ""} />}
        </FormField>
      ))}
      {signIn ? (
        <p className="text-sm text-muted-foreground">{preset === "codex" ? t("providers.codexNote") : preset === "claude-oauth" ? t("providers.claudeNote") : t("providers.chatGPTNote")}</p>
      ) : (
        <FormField control={form.control} name="secret" label={t("providers.credential")} description={chosen?.platform ? t("providers.platformHint") : t("providers.secretHint")}>
          {(field) => (chosen?.platform === "vertex" ? <Textarea {...field} spellCheck={false} className="min-h-28 font-mono text-[13px]" placeholder='{"type": "service_account", ...}' /> : <Input {...field} type="password" autoComplete="off" />)}
        </FormField>
      )}
      {preset === "anthropic" && (
        <a className="text-sm text-link underline-offset-4 hover:underline" href="https://console.anthropic.com/settings/keys" target="_blank" rel="noreferrer">
          {t("providers.anthropicConsole")}
        </a>
      )}
    </FormDialog>
  );
}
