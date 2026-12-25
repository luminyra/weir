import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { Plus, Trash2 } from "lucide-react";
import { type ReactNode } from "react";
import { useWatch, type UseFormReturn } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Advanced } from "@/components/advanced";
import { TagInput } from "@/components/tag-input";
import { api, enc, type Model } from "@/lib/api";
import type { KV } from "@/lib/kv";
import { allMeters, blankServiceTier, blankTier, commonMeters, fromPriceDraft, otherMeters, type PriceDraft, serviceTierNames, type ServiceTierDraft, type TierDraft, toPriceDraft, validatePrice } from "@/lib/price";
import { decimal, required, whole } from "@/lib/schemas";
import { i18n } from "@/lib/text";

// rateOf reads one meter's rate of a model's own price.
export function rateOf(m: Model, meter: string): string | undefined {
  return (m.price as { rates?: Record<string, string> } | undefined)?.rates?.[meter];
}

const rateRows = z.array(z.object({ key: z.string(), value: decimal }));
// above stays text, as the draft keeps it; it must be a whole number.
const tier = z.object({ above: z.string().trim().regex(/^\d*$/, { error: () => i18n.t("forms.whole") }), on: z.string(), rates: rateRows });

export const modelSchema = z.object({
  name: required,
  price: z.object({
    rates: z.record(z.string(), decimal),
    more: rateRows,
    tiers: z.array(tier),
    serviceTiers: z.array(z.object({ name: z.string(), factor: decimal, rates: rateRows, tiers: z.array(tier) })),
    extra: z.record(z.string(), z.unknown()),
  }),
  context_window: whole(),
  max_output_tokens: whole(),
});

type Values = z.input<typeof modelSchema>;

export function modelValues(m: Model = { name: "" }): Values {
  return {
    name: m.name,
    price: toPriceDraft(m.price) as Values["price"],
    context_window: m.context_window ? String(m.context_window) : "",
    max_output_tokens: m.max_output_tokens ? String(m.max_output_tokens) : "",
  };
}

// ModelEditor sets a model's own price and limits: the common rates as
// fields, and under them, folded, the other meters, the prices for long
// requests and those of service tiers such as batch. The page that opens
// it resets the form.
export function ModelEditor({ form, model, onClose }: { form: UseFormReturn<Values, unknown, z.output<typeof modelSchema>>; model: Model | null; onClose: () => void }) {
  const { t } = useTranslation();
  const existing = !!model?.updated_at;
  const price = useWatch({ control: form.control, name: "price" }) as PriceDraft;
  const setPrice = (patch: Partial<PriceDraft>) => form.setValue("price", { ...price, ...patch } as Values["price"], { shouldDirty: true });
  const advancedCount = price.more.length + price.tiers.length + price.serviceTiers.length;
  const meterName = (m: string) => t(`models.meterNames.${m}`, { defaultValue: m });
  const meterItems = allMeters.map((m) => ({ value: m, label: meterName(m) }));
  return (
    <FormDialog
      form={form}
      open={model !== null}
      onOpenChange={(next) => !next && onClose()}
      wide
      title={existing ? t("common.editTitle", { name: model?.name }) : t("models.settings")}
      onSubmit={(v) => {
        const bad = Object.entries(validatePrice(v.price as PriceDraft))[0];
        if (bad) return Promise.reject(new Error(`${bad[0]}: ${t(bad[1])}`));
        return api.put(`/weir/v1/admin/models/${enc(v.name)}`, { price: fromPriceDraft(v.price as PriceDraft), context_window: v.context_window ?? 0, max_output_tokens: v.max_output_tokens ?? 0 });
      }}
    >
      <FormField control={form.control} name="name" label={t("common.model")} description={t("models.nameHint")}>
        {(field) => <Input {...field} disabled={existing} className="font-mono" />}
      </FormField>
      <div className="flex flex-col gap-2">
        <span className="text-sm font-medium">{t("models.price")}</span>
        <span className="-mt-1 text-xs text-muted-foreground">{t("models.perMillionHint")}</span>
        <div className="grid gap-4 sm:grid-cols-3">
          {commonMeters.map((m) => (
            <FormField key={m} control={form.control} name={`price.rates.${m}`} label={<span className="font-normal text-muted-foreground">{meterName(m)}</span>}>
              {(field) => <Input {...field} value={field.value ?? ""} inputMode="decimal" placeholder="$" />}
            </FormField>
          ))}
        </div>
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField control={form.control} name="context_window" label={t("models.contextWindow")}>
          {(field) => <Input {...field} inputMode="numeric" placeholder="200000" />}
        </FormField>
        <FormField control={form.control} name="max_output_tokens" label={t("models.maxOutputTokens")}>
          {(field) => <Input {...field} inputMode="numeric" placeholder="64000" />}
        </FormField>
      </div>
      <Advanced invalid={!!form.formState.errors.price} summary={advancedCount ? t("models.advancedCount", { count: advancedCount }) : t("models.advancedSummary")}>
        <Part title={t("models.otherMeters")} hint={t("models.otherMetersHint")}>
          <RateRows rows={price.more} onChange={(more) => setPrice({ more })} items={otherMeters.map((m) => ({ value: m, label: meterName(m) }))} />
        </Part>
        <Part title={t("models.tiers")} hint={t("models.tiersHint")}>
          <Tiers tiers={price.tiers} onChange={(tiers) => setPrice({ tiers })} items={meterItems} />
        </Part>
        <Part title={t("models.serviceTiers")} hint={t("models.serviceTiersHint")}>
          <div className="flex flex-col gap-3">
            {price.serviceTiers.map((s, i) => {
              const setS = (patch: Partial<ServiceTierDraft>) => setPrice({ serviceTiers: price.serviceTiers.map((x, j) => (j === i ? { ...x, ...patch } : x)) });
              return (
                <div key={i} className="flex flex-col gap-3 rounded-xl border bg-muted/30 p-4">
                  <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1fr)_2.5rem] items-end gap-3">
                    <label className="flex flex-col gap-1.5 text-sm">
                      <span className="text-xs text-muted-foreground">{t("models.serviceTierName")}</span>
                      <SelectDropdown value={s.name} onChange={(name) => setS({ name })} items={[...new Set([...serviceTierNames, s.name])].filter(Boolean).map((n) => ({ value: n, label: t(`models.serviceTierNames.${n}`, { defaultValue: n }) }))} />
                    </label>
                    <label className="flex flex-col gap-1.5 text-sm">
                      <span className="text-xs text-muted-foreground">{t("models.factor")}</span>
                      <Input value={s.factor} inputMode="decimal" placeholder={t("models.factorPlaceholder")} onChange={(e) => setS({ factor: e.target.value })} />
                    </label>
                    <Button type="button" variant="quiet" size="icon" aria-label={t("common.remove")} onClick={() => setPrice({ serviceTiers: price.serviceTiers.filter((_, j) => j !== i) })}>
                      <Trash2 />
                    </Button>
                  </div>
                  <span className="text-xs text-muted-foreground">{t("models.serviceRates")}</span>
                  <RateRows rows={s.rates} onChange={(rates) => setS({ rates })} items={meterItems} />
                </div>
              );
            })}
            <div>
              <Button type="button" size="sm" variant="outline" onClick={() => setPrice({ serviceTiers: [...price.serviceTiers, blankServiceTier(serviceTierNames.find((n) => !price.serviceTiers.some((s) => s.name === n)) ?? "")] })}>
                <Plus />
                {t("models.addServiceTier")}
              </Button>
            </div>
          </div>
        </Part>
      </Advanced>
    </FormDialog>
  );
}

// RateRows is a list of meters, each picked from a menu, with its rate.
function RateRows({ rows, onChange, items }: { rows: KV[]; onChange: (rows: KV[]) => void; items: { value: string; label: string }[] }) {
  const { t } = useTranslation();
  const set = (i: number, patch: Partial<KV>) => onChange(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  const known = new Set(items.map((x) => x.value));
  return (
    <div className="flex flex-col gap-2">
      {rows.map((r, i) => (
        <div key={i} className="grid grid-cols-[minmax(0,1fr)_9rem_2.5rem] gap-2">
          <SelectDropdown aria-label={t("models.meter")} value={r.key} onChange={(key) => set(i, { key })} items={known.has(r.key) || !r.key ? items : [...items, { value: r.key, label: r.key }]} />
          <Input aria-label={t("models.rate")} value={r.value} inputMode="decimal" placeholder="$" onChange={(e) => set(i, { value: e.target.value })} />
          <Button type="button" variant="quiet" size="icon" aria-label={t("common.remove")} onClick={() => onChange(rows.filter((_, j) => j !== i))}>
            <Trash2 />
          </Button>
        </div>
      ))}
      <div>
        <Button type="button" size="sm" variant="outline" onClick={() => onChange([...rows, { key: items.find((x) => !rows.some((r) => r.key === x.value))?.value ?? "", value: "" }])}>
          <Plus />
          {t("models.addRate")}
        </Button>
      </div>
    </div>
  );
}

// Tiers are prices that replace the base rates once a request's prompt
// passes a size, such as long-context pricing.
function Tiers({ tiers, onChange, items }: { tiers: TierDraft[]; onChange: (tiers: TierDraft[]) => void; items: { value: string; label: string }[] }) {
  const { t } = useTranslation();
  const set = (i: number, patch: Partial<TierDraft>) => onChange(tiers.map((x, j) => (j === i ? { ...x, ...patch } : x)));
  return (
    <div className="flex flex-col gap-3">
      {tiers.map((x, i) => (
        <div key={i} className="flex flex-col gap-3 rounded-xl border bg-muted/30 p-4">
          <div className="flex items-end gap-3">
            <label className="flex flex-1 flex-col gap-1.5 text-sm">
              <span className="text-xs text-muted-foreground">{t("models.above")}</span>
              <Input value={x.above} inputMode="numeric" placeholder="200000" onChange={(e) => set(i, { above: e.target.value })} />
            </label>
            <Button type="button" variant="quiet" size="icon" aria-label={t("common.remove")} onClick={() => onChange(tiers.filter((_, j) => j !== i))}>
              <Trash2 />
            </Button>
          </div>
          <label className="flex flex-col gap-1.5 text-sm">
            <span className="text-xs text-muted-foreground">{t("models.countedOn")}</span>
            <TagInput value={x.on} mono placeholder={t("models.countedOnPlaceholder")} suggestions={items.slice(0, 5)} onChange={(on) => set(i, { on })} />
          </label>
          <span className="text-xs text-muted-foreground">{t("models.tierRates")}</span>
          <RateRows rows={x.rates} onChange={(rates) => set(i, { rates })} items={items} />
        </div>
      ))}
      <div>
        <Button type="button" size="sm" variant="outline" onClick={() => onChange([...tiers, blankTier()])}>
          <Plus />
          {t("models.addTier")}
        </Button>
      </div>
    </div>
  );
}

function Part({ title, hint, children }: { title: string; hint: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-2">
      <div>
        <h3 className="text-sm font-medium">{title}</h3>
        <p className="text-xs text-muted-foreground">{hint}</p>
      </div>
      {children}
    </section>
  );
}
