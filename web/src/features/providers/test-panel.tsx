import { zodResolver } from "@hookform/resolvers/zod";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FormField } from "@luminyra/console/form-field";
import { Section } from "@luminyra/console/section";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Field, FieldLabel } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Spinner } from "@luminyra/console/ui/spinner";
import { useMutation, useQuery } from "@tanstack/react-query";
import { FlaskConical } from "lucide-react";
import { useEffect, useRef } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { api, type Credential } from "@/lib/api";
import { testModel } from "@/lib/presets";
import { presetModelsQuery } from "@/lib/queries";
import { required } from "@/lib/schemas";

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
// The model field starts on the preset's cheapest model; auto, on a
// provider just added, sends the test at once, so that a wrong key shows
// before any route depends on it.
export function TestPanel({ path, preset, credentials, auto, onAuto, rerun = 0 }: { path: string; preset?: string; credentials: Credential[]; auto?: boolean; onAuto?: () => void; rerun?: number }) {
  const { t } = useTranslation();
  const known = useQuery(presetModelsQuery);
  const suggested = testModel(known.data ?? [], preset);
  const form = useForm({ resolver: zodResolver(testSchema), defaultValues: { model: "", credential: "" } });
  // A test changes nothing, so no list needs reading again.
  const test = useMutation({ meta: { inline: true, invalidates: false }, mutationFn: (v: z.output<typeof testSchema>) => api.post<{ results: ProbeResult[] }>(`${path}/test`, v).then((r) => r.results) });
  const { mutate } = test;
  // The model is filled, and the automatic test sent, once the known
  // models arrive: once only, even as StrictMode runs effects twice.
  const filled = useRef(false);
  useEffect(() => {
    if (filled.current || !known.data) return;
    filled.current = true;
    if (suggested && !form.getValues("model")) form.setValue("model", suggested);
    if (auto && suggested) {
      onAuto?.();
      mutate({ model: suggested, credential: "" });
    }
  }, [known.data, suggested, auto, onAuto, form, mutate]);
  // rerun counts the tests asked for from elsewhere, such as "save and
  // test" in the settings: each new count sends one with the model typed.
  const ran = useRef(rerun);
  useEffect(() => {
    if (rerun === ran.current) return;
    ran.current = rerun;
    const model = form.getValues("model") || suggested;
    if (model) mutate({ model, credential: form.getValues("credential") });
  }, [rerun, form, mutate, suggested]);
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
          {/* An empty label keeps the button on the fields' row, however
              tall a label renders. */}
          <Field className="w-auto">
            <FieldLabel aria-hidden="true" className="max-sm:hidden"> </FieldLabel>
            <Button type="submit" variant="outline" disabled={test.isPending}>
              {test.isPending ? <Spinner data-icon="inline-start" /> : <FlaskConical data-icon="inline-start" />}
              {test.isPending ? t("providers.testing") : t("providers.sendTest")}
            </Button>
          </Field>
        </form>
        <ErrorAlert error={test.error} />
        {test.data && (
          <ul className="divide-y rounded-xl border">
            {test.data.map((r) => (
              <li key={r.dialect + r.url} className="flex flex-col gap-1 px-4 py-3 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <Badge variant={r.ok ? "success" : "destructive"}>{r.ok ? t("providers.testOk") : r.status || t("common.failed")}</Badge>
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
