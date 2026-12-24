import { zodResolver } from "@hookform/resolvers/zod";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { Checkbox } from "@luminyra/console/ui/checkbox";
import { Field, FieldDescription, FieldLabel, FieldLegend, FieldSet } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { useQuery } from "@tanstack/react-query";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Advanced } from "@/components/advanced";
import { PolicySelect } from "@/components/policy-select";
import { TagInput } from "@/components/tag-input";
import { useSession } from "@/context/session";
import { type Application, api, enc } from "@/lib/api";
import { providersQuery, routesQuery } from "@/lib/queries";
import { list, required, whole } from "@/lib/schemas";

const appSchema = z.object({ name: required, allowed: list, allowed_providers: z.array(z.string()), max_concurrency: whole(), safety_policy: z.string(), durable_usage: z.boolean(), ward_app_id: z.string().trim() });

type AppValues = z.input<typeof appSchema>;

const appValues = (a?: Application): AppValues => ({ name: a?.name ?? "", allowed: a ? a.allowed.join(", ") : "*", allowed_providers: a?.allowed_providers ?? ["*"], max_concurrency: a ? String(a.max_concurrency ?? 0) : "", safety_policy: a?.safety_policy ?? "", durable_usage: a?.durable_usage ?? false, ward_app_id: a?.ward_app_id ?? "" });

// AppEditor adds an application, or edits one's name, the models and
// providers it grants and its concurrency limit.
export function AppEditor({ editing, onClose }: { editing: Application | "new" | null; onClose: () => void }) {
  const { t } = useTranslation();
  const { ward } = useSession();
  const providers = useQuery(providersQuery);
  const routes = useQuery(routesQuery);
  const form = useForm({ resolver: zodResolver(appSchema), defaultValues: appValues() });
  useResetOn(editing, (e) => e && form.reset(appValues(e === "new" ? undefined : e)));
  const chosen = useWatch({ control: form.control, name: "allowed_providers" });
  const providerNames = new Map((providers.data ?? []).map((p) => [p.id, p.name]));
  // Providers granted but since deleted stay listed, so they can be taken away.
  const grantable = [...providerNames.entries(), ...chosen.filter((id) => id !== "*" && !providerNames.has(id)).map((id): [string, string] => [id, id])];
  return (
    <FormDialog
      form={form}
      open={editing !== null}
      onOpenChange={(next) => !next && onClose()}
      title={editing === "new" ? t("applications.add") : t("applications.edit")}
      onSubmit={(v) => {
        const linked = editing === "new" ? "" : (editing?.ward_app_id ?? "");
        // weir asks ward about a link that is sent, so only a changed one is.
        const link = v.ward_app_id === linked ? {} : { ward_app_id: v.ward_app_id, ward_issuer: v.ward_app_id ? (ward?.issuer ?? "") : "" };
        const body = { name: v.name, allowed: v.allowed, allowed_providers: v.allowed_providers, max_concurrency: v.max_concurrency ?? 0, safety_policy: v.safety_policy || null, durable_usage: v.durable_usage, ...link };
        return editing === "new" || !editing ? api.post("/weir/v1/admin/apps", body) : api.patch(`/weir/v1/admin/apps/${enc(editing.id)}`, body);
      }}
    >
      <FormField control={form.control} name="name" label={t("common.name")}>
        {(field) => <Input {...field} />}
      </FormField>
      <FormField control={form.control} name="allowed" label={t("keys.allowedModels")} description={t("applications.allowedHint")}>
        {(field) => <TagInput id={field.id} value={field.value} onChange={field.onChange} mono placeholder={t("keys.allowedPlaceholder")} suggestions={[{ value: "*", label: t("common.everything") }, ...(routes.data ?? []).map((r) => ({ value: r.name }))]} />}
      </FormField>
      <FormField control={form.control} name="allowed_providers">
        {(field) => {
          const all = field.value.includes("*");
          return (
            <FieldSet className="gap-3">
              <FieldLegend variant="label" className="mb-0">
                {t("nav.pages.providers")}
              </FieldLegend>
              <Field orientation="horizontal">
                <Checkbox id="providers-all" checked={all} onCheckedChange={(on) => field.onChange(on ? ["*"] : [])} />
                <FieldLabel htmlFor="providers-all" className="font-normal">
                  {t("applications.allProviders")}
                </FieldLabel>
              </Field>
              {!all && (
                <>
                  <FieldDescription>{t("applications.providersHint")}</FieldDescription>
                  <ErrorAlert error={providers.error} />
                  <div className="grid max-h-40 gap-2 overflow-auto">
                    {grantable.map(([id, label]) => (
                      <Field key={id} orientation="horizontal">
                        <Checkbox id={`provider-${id}`} checked={field.value.includes(id)} onCheckedChange={(on) => field.onChange(on ? [...field.value, id] : field.value.filter((v) => v !== id))} />
                        <FieldLabel htmlFor={`provider-${id}`} className="font-normal">
                          {label}
                        </FieldLabel>
                      </Field>
                    ))}
                  </div>
                </>
              )}
            </FieldSet>
          );
        }}
      </FormField>
      <Advanced invalid={!!form.formState.errors.max_concurrency}>
        <FormField control={form.control} name="max_concurrency" label={t("common.concurrencyLimit")} description={t("applications.concurrencyHint")}>
          {(field) => <Input {...field} inputMode="numeric" placeholder={t("common.unlimited")} />}
        </FormField>
        <FormField control={form.control} name="safety_policy" label={t("safety.policy")} description={t("applications.safetyHint")}>
          {(field) => <PolicySelect id={field.id} value={field.value} onChange={field.onChange} />}
        </FormField>
        <FormField control={form.control} name="durable_usage" description={t("applications.durableHint")}>
          {(field) => (
            <Field orientation="horizontal">
              <Checkbox id={field.id} aria-describedby={field["aria-describedby"]} checked={field.value} onCheckedChange={(on) => field.onChange(on)} />
              <FieldLabel htmlFor={field.id} className="font-normal">
                {t("applications.durable")}
              </FieldLabel>
            </Field>
          )}
        </FormField>
        {(ward || (editing && editing !== "new" && editing.ward_app_id)) && (
          <FormField control={form.control} name="ward_app_id" label={t("applications.wardApp")} description={t("applications.wardAppHint")}>
            {(field) => <Input {...field} className="font-mono" spellCheck={false} />}
          </FormField>
        )}
      </Advanced>
    </FormDialog>
  );
}
