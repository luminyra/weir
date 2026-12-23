import { zodResolver } from "@hookform/resolvers/zod";
import { Link } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { Pencil, Plus, Search } from "lucide-react";
import { useState } from "react";
import { useForm, type UseFormReturn } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { z } from "zod";

import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { SelectDropdown } from "@/components/select-dropdown";
import { Hint } from "@/components/when";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { FieldDescription } from "@/components/ui/field";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { api, type Model, type PresetModel, type Provider, type Route } from "@/lib/api";
import { perMillion, rate, tokens } from "@/lib/presets";
import { presetModelsQuery, providersQuery } from "@/lib/queries";
import { required } from "@/lib/schemas";
import { BrandMark, Labelled, PresetMark } from "@/components/brand";
import { brandOfModel, brandOfPreset } from "@/lib/brands";

// A price from the preset is the usual case and stays plain text; any
// other source is marked, your own most strongly.
const sources = {
  custom: "outline",
  catalog_file: "secondary",
  synced: "secondary",
  preset: "secondary",
  litellm_file: "secondary",
} as const;

const useSchema = z.object({ provider: required });

// KnownModels lists the built-in models of the provider presets with the
// price weir charges for each, and creates their routes in one step.
export function KnownModels({ onOverride }: { onOverride: (m: Model) => void }) {
  const { t } = useTranslation();
  const known = useQuery(presetModelsQuery);
  const providers = useQuery(providersQuery);
  const [query, setQuery] = useState("");
  const [preset, setPreset] = useState("");
  const [using, setUsing] = useState<PresetModel[] | null>(null);
  const form = useForm({ resolver: zodResolver(useSchema), defaultValues: { provider: "" } });
  const configured = (p: string) => (providers.data ?? []).filter((x) => x.preset === p);
  const use = (models: PresetModel[]) => {
    form.reset({ provider: configured(models[0].preset)[0]?.name ?? "" });
    setUsing(models);
  };
  const presets = [...new Set((known.data ?? []).map((m) => m.preset))];
  const q = query.trim().toLowerCase();
  const rows = (known.data ?? []).filter((m) => (!preset || m.preset === preset) && (!q || m.model.toLowerCase().includes(q) || (m.info.name ?? "").toLowerCase().includes(q)));

  const price = (m: PresetModel, meter: string) => {
    const usd = rate(m.charged ?? m.price, meter);
    if (usd === undefined) return <span className="text-muted-foreground">—</span>;
    const listed = m.price_source === "preset" ? rate(m.listed_price, meter) : undefined;
    if (listed === undefined) return perMillion(usd);
    return (
      <Hint content={t("models.listedCNY", { price: perMillion(listed, "¥") })}>
        <span className="underline decoration-dotted underline-offset-4">{perMillion(usd)}</span>
      </Hint>
    );
  };
  const sortPrice = (meter: string) => (m: PresetModel) => rate(m.charged ?? m.price, meter) ?? -1;

  const col = columns<PresetModel>();
  const cols = col.columns([
    col.accessor("model", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.model")} />,
      cell: ({ row: { original: m } }) => (
        <div className="group/brand flex min-w-0 items-center gap-3">
          <BrandMark brand={brandOfModel(m.model) ?? brandOfPreset(m.preset)} name={m.model} size="md" tile className="group-hover/brand:scale-110" />
          <div className="flex max-w-52 min-w-0 @max-3xl/table:max-w-40 flex-col">
          <Link to="/models/$name" params={{ name: m.model }} title={m.model} className="truncate font-medium text-link hover:underline">
            {m.model}
          </Link>
          <span className="truncate text-xs text-muted-foreground">{[m.info.name && m.info.name !== m.model ? m.info.name : "", m.kind ?? ""].filter(Boolean).join(" · ") || " "}</span>
          </div>
        </div>
      ),
    }),
    col.accessor("preset", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.provider")} />, meta: { className: "@max-[52rem]/table:hidden" }, cell: ({ getValue }) => <Labelled mark={<PresetMark preset={getValue()} size="xs" />} className="whitespace-nowrap">{getValue()}</Labelled> }),
    col.accessor(sortPrice("input_tokens"), { id: "input", header: ({ column }) => <DataTableColumnHeader column={column} title={t("models.inputPerM")} />, meta: { align: "right" }, cell: ({ row }) => price(row.original, "input_tokens") }),
    col.accessor(sortPrice("output_tokens"), { id: "output", header: ({ column }) => <DataTableColumnHeader column={column} title={t("models.outputPerM")} />, meta: { align: "right" }, cell: ({ row }) => price(row.original, "output_tokens") }),
    col.accessor(sortPrice("cache_read_tokens"), {
      id: "cacheRead",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("models.cacheReadPerM")} />,
      meta: { align: "right", className: "max-2xl:hidden" },
      cell: ({ row }) => price(row.original, "cache_read_tokens"),
    }),
    col.accessor((m) => m.info.context ?? 0, { id: "context", header: ({ column }) => <DataTableColumnHeader column={column} title={t("models.context")} />, meta: { align: "right", className: "@max-[52rem]/table:hidden" }, cell: ({ getValue }) => (getValue() ? tokens(getValue()) : "—") }),
    col.display({
      id: "source",
      header: t("models.priceFrom"),
      cell: ({ row: { original: m } }) =>
        m.price_source ? (
          <Hint content={m.price_source === "preset" ? t("models.checked", { day: m.checked }) : t("models.wins")}>
            <Badge variant={sources[m.price_source]}>{t(`models.sources.${m.price_source}`)}</Badge>
          </Hint>
        ) : (
          <Badge variant="warning">{t("common.unpriced")}</Badge>
        ),
    }),
    col.display({
      id: "routes",
      header: t("nav.pages.routes"),
      meta: { className: "@max-[62rem]/table:hidden" },
      cell: ({ row: { original: m } }) =>
        m.routes?.length ? (
          <span className="flex max-w-36 flex-col gap-0.5">
            {m.routes.map((r) => (
              <span key={r} title={r} className="truncate">
                {r}
              </span>
            ))}
          </span>
        ) : (
          <span className="text-muted-foreground">—</span>
        ),
    }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: m } }) => (
        <div className="flex justify-end gap-1">
          {configured(m.preset).length > 0 ? (
            <Button size="xs" variant="outline" onClick={() => use([m])}>
              <Plus />
              {t("models.route")}
            </Button>
          ) : (
            <Hint content={t("models.addProviderFirst", { preset: m.preset })}>
              <Button size="xs" variant="outline" disabled>
                <Plus />
                {t("models.route")}
              </Button>
            </Hint>
          )}
          <Button
            size="icon-xs"
            variant="ghost"
            aria-label={t("models.setOwnPrice")}
            onClick={() => onOverride({ name: m.model, price: (m.charged ?? m.price) as Record<string, unknown> | undefined, context_window: m.info.context, max_output_tokens: m.info.output })}
          >
            <Pencil />
          </Button>
        </div>
      ),
    }),
  ]);
  return (
    <>
      <ErrorAlert error={known.error ?? providers.error} className="mb-4" />
      <Card className="py-0">
        <DataTable
          key={`${preset}/${q}`}
          columns={cols}
          rowId={(m) => `${m.preset}/${m.model}`}
          data={rows}
          loading={known.isPending}
          empty={t("models.noKnownMatch")}
          toolbar={
            <>
              <InputGroup className="h-8 w-full sm:w-64">
                <InputGroupAddon>
                  <Search />
                </InputGroupAddon>
                <InputGroupInput aria-label={t("models.search")} placeholder={t("models.search")} value={query} onChange={(e) => setQuery(e.target.value)} />
              </InputGroup>
              <SelectDropdown size="sm" className="w-48" aria-label={t("common.provider")} value={preset} onChange={setPreset} items={[{ value: "", label: t("models.allProviders") }, ...presets.map((p) => ({ value: p, label: p }))]} />
              {preset && configured(preset).length > 0 && rows.length > 0 && (
                <Button size="sm" onClick={() => use(rows)}>
                  <Plus />
                  {t("models.routeAll", { count: rows.length })}
                </Button>
              )}
            </>
          }
        />
      </Card>
      <UsePresets form={form} models={using} providers={using ? configured(using[0].preset) : []} onClose={() => setUsing(null)} />
    </>
  );
}

// UsePresets creates the routes of built-in models on a provider.
function UsePresets({ form, models, providers, onClose }: { form: UseFormReturn<{ provider: string }>; models: PresetModel[] | null; providers: Provider[]; onClose: () => void }) {
  const { t } = useTranslation();
  return (
    <FormDialog
      form={form}
      open={models !== null}
      onOpenChange={(next) => !next && onClose()}
      title={models?.length === 1 ? t("models.routeOne", { model: models[0].model }) : t("models.routeMany", { count: models?.length ?? 0 })}
      submitLabel={t("common.create")}
      done={null}
      onSubmit={async (v) => {
        const r = await api.post<{ created: Route[]; skipped?: { model: string; route?: string; reason: string }[] }>("/weir/v1/admin/presets/routes", { provider: v.provider, models: models?.map((m) => m.model) });
        const made = r.created.map((x) => x.name).join(", ");
        if (made) toast.success(t("models.created", { names: made }));
        for (const s of r.skipped ?? []) toast.error(`${s.route ?? s.model}: ${s.reason}`);
      }}
    >
      <FormField control={form.control} name="provider" label={t("common.provider")} description={t("models.providerHint")}>
        {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={providers.map((p) => ({ value: p.name, label: p.name }))} />}
      </FormField>
      <div className="flex flex-col gap-2">
        <span className="text-sm font-medium">{t("nav.pages.routes")}</span>
        <ul className="flex max-h-64 flex-col divide-y overflow-y-auto rounded-lg border">
          {models?.map((m) => (
            <li key={m.model} className="flex items-center justify-between gap-3 px-3 py-2 text-sm">
              <span>{m.route}</span>
              <span className="truncate text-xs text-muted-foreground">→ {m.model}</span>
            </li>
          ))}
        </ul>
        <FieldDescription>{t("models.takenSkipped")}</FieldDescription>
      </div>
    </FormDialog>
  );
}
