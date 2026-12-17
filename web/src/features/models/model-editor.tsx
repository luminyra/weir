import { useWatch, type UseFormReturn } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { api, enc, type Model } from "@/lib/api";
import { decimal, json, required, whole } from "@/lib/schemas";

// The meters most prices need; others go through the JSON editor.
const meters = ["input_tokens", "output_tokens", "cache_read_tokens", "cache_write_5m_tokens", "cache_write_1h_tokens"] as const;

// rateOf reads one meter's rate of a model's own price.
export function rateOf(m: Model, meter: string): string | undefined {
  return (m.price as { rates?: Record<string, string> } | undefined)?.rates?.[meter];
}

export const modelSchema = z
  .object({
    name: required,
    rates: z.object(Object.fromEntries(meters.map((m) => [m, decimal])) as Record<(typeof meters)[number], typeof decimal>),
    context_window: whole(),
    max_output_tokens: whole(),
    advanced: z.boolean(),
    json: z.string(),
  })
  .superRefine((v, ctx) => {
    if (!v.advanced) return;
    const parsed = json.safeParse(v.json);
    if (!parsed.success) ctx.addIssue({ code: "custom", path: ["json"], message: parsed.error.issues[0].message });
  });

type Values = z.input<typeof modelSchema>;

export function modelValues(m: Model = { name: "" }): Values {
  return {
    name: m.name,
    rates: Object.fromEntries(meters.map((k) => [k, rateOf(m, k) ?? ""])) as Values["rates"],
    context_window: m.context_window ? String(m.context_window) : "",
    max_output_tokens: m.max_output_tokens ? String(m.max_output_tokens) : "",
    advanced: false,
    json: "",
  };
}

// body is the model settings the form describes, the fields' rates over
// the rest of the model's price.
function body(v: z.output<typeof modelSchema>, model: Model | null) {
  const rates = Object.fromEntries(Object.entries(v.rates).filter(([, r]) => r !== ""));
  const old = (model?.price as Record<string, unknown> | undefined) ?? {};
  return {
    price: Object.keys(rates).length || Object.keys(old).length ? { ...old, rates } : undefined,
    context_window: v.context_window ?? 0,
    max_output_tokens: v.max_output_tokens ?? 0,
  };
}

// ModelEditor sets a model's own price and limits; tiers and service tiers
// are edited as JSON. The page that opens it resets the form.
export function ModelEditor({ form, model, onClose }: { form: UseFormReturn<Values, unknown, z.output<typeof modelSchema>>; model: Model | null; onClose: () => void }) {
  const { t } = useTranslation();
  const advanced = useWatch({ control: form.control, name: "advanced" });
  const existing = !!model?.updated_at;
  return (
    <FormDialog
      form={form}
      open={model !== null}
      onOpenChange={(next) => !next && onClose()}
      wide
      title={existing ? t("common.editTitle", { name: model?.name }) : t("models.settings")}
      onSubmit={(v) => api.put(`/weir/v1/admin/models/${enc(v.name)}`, v.advanced ? JSON.parse(v.json) : body(v, model))}
    >
      <FormField control={form.control} name="name" label={t("common.model")} description={t("models.nameHint")}>
        {(field) => <Input {...field} disabled={existing} className="font-mono" />}
      </FormField>
      {advanced ? (
        <FormField control={form.control} name="json" label="JSON">
          {(field) => <Textarea {...field} spellCheck={false} className="min-h-80 font-mono text-[13px]" />}
        </FormField>
      ) : (
        <>
          <div className="grid gap-4 sm:grid-cols-3">
            {meters.map((m) => (
              <FormField key={m} control={form.control} name={`rates.${m}`} label={<code className="font-mono text-xs">{m}</code>}>
                {(field) => <Input {...field} inputMode="decimal" placeholder="0" />}
              </FormField>
            ))}
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField control={form.control} name="context_window" label={t("models.contextWindow")}>
              {(field) => <Input {...field} inputMode="numeric" />}
            </FormField>
            <FormField control={form.control} name="max_output_tokens" label={t("models.maxOutputTokens")}>
              {(field) => <Input {...field} inputMode="numeric" />}
            </FormField>
          </div>
        </>
      )}
      <div>
        <Button
          type="button"
          size="sm"
          variant="ghost"
          onClick={() => {
            if (!advanced) {
              const v = modelSchema.safeParse({ ...form.getValues(), advanced: false });
              const now = v.success ? body(v.data, model) : { price: model?.price, context_window: model?.context_window ?? 0, max_output_tokens: model?.max_output_tokens ?? 0 };
              form.setValue("json", JSON.stringify({ ...now, price: now.price ?? { rates: {} } }, null, 2));
            }
            form.setValue("advanced", !advanced);
          }}
        >
          {advanced ? t("models.backToForm") : t("models.asJSON")}
        </Button>
      </div>
    </FormDialog>
  );
}
