import { zodResolver } from "@hookform/resolvers/zod";
import { ComboboxDropdown } from "@luminyra/console/combobox-dropdown";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button } from "@luminyra/console/ui/button";
import { FieldLegend, FieldSet } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Plus, X } from "lucide-react";
import { type ReactElement, useState } from "react";
import { type Control, useFieldArray, useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Advanced } from "@/components/advanced";
import { PolicySelect } from "@/components/policy-select";
import { Autocomplete, AutocompleteContent, AutocompleteEmpty, AutocompleteInput, AutocompleteItem, AutocompleteList } from "@/components/ui/autocomplete";
import { api, enc, type Route } from "@/lib/api";
import { providerSuggestions, type Suggestion, unlisted } from "@/lib/presets";
import { presetModelsQuery, providersQuery, routesQuery } from "@/lib/queries";
import { required, whole } from "@/lib/schemas";

export const kinds = ["chat", "embedding", "rerank", "transcription", "speech", "image"];
export const strategies = ["priority", "weighted", "fastest", "quota", "least_loaded"] as const;
export const stickinesses = ["auto", "session", "off"] as const;

// How a route handles requests that ask to search the web, over its
// providers' own setting; empty leaves it to them.
export const searchModes = ["native", "off", "reject"] as const;

export const isSearchMode = (s?: string): s is (typeof searchModes)[number] => (searchModes as readonly string[]).includes(s ?? "");
export const isStrategy = (s: string): s is (typeof strategies)[number] => (strategies as readonly string[]).includes(s);
export const isStickiness = (s: string): s is (typeof stickinesses)[number] => (stickinesses as readonly string[]).includes(s);

const target = z.object({ type: z.enum(["model", "route"]), provider: z.string(), model: z.string().trim(), route: z.string(), priority: whole(), weight: whole() });

const schema = z.object({
  name: required,
  description: z.string().trim(),
  kind: z.string(),
  strategy: z.string(),
  stickiness: z.string(),
  queue_limit: whole(128),
  queue_wait_ms: whole(10000),
  web_search: z.string(),
  safety_policy: z.string(),
  targets: z.array(target),
});

type Values = z.input<typeof schema>;

const blankTarget: Values["targets"][number] = { type: "model", provider: "", model: "", route: "", priority: "", weight: "" };

const text = (n?: number) => (n ? String(n) : "");

function values(r?: Route): Values {
  if (!r) return { name: "", description: "", kind: "chat", strategy: "priority", stickiness: "auto", queue_limit: "0", queue_wait_ms: "0", web_search: "", safety_policy: "", targets: [blankTarget] };
  return {
    name: r.name,
    description: r.description ?? "",
    kind: r.kind,
    strategy: r.strategy,
    stickiness: r.stickiness,
    queue_limit: String(r.queue_limit ?? 0),
    queue_wait_ms: String(r.queue_wait_ms ?? 0),
    web_search: r.web_search ?? "",
    safety_policy: r.safety_policy ?? "",
    targets: r.targets.map((x) => ({ type: x.route ? "route" : "model", provider: x.provider ?? "", model: x.model ?? "", route: x.route ?? "", priority: text(x.priority), weight: text(x.weight) })),
  };
}

// RouteEditor creates a route, or edits one's name, strategy and targets;
// rewrite rules stay as they are.
export function RouteEditor({ route, trigger }: { route?: Route; trigger: ReactElement }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: values(route) });
  const targets = useFieldArray({ control: form.control, name: "targets" });
  const name = useWatch({ control: form.control, name: "name" });
  const providers = useQuery({ ...providersQuery, enabled: open });
  const routes = useQuery({ ...routesQuery, enabled: open });
  const strategyItems = strategies.map((s) => ({ value: s, label: t(`routes.strategies.${s}`) }));
  const stickinessItems = stickinesses.map((s) => ({ value: s, label: t(`routes.stickinesses.${s}`) }));
  return (
    <FormDialog
      form={form}
      trigger={trigger}
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset(values(route));
        setOpen(next);
      }}
      wide
      title={route ? t("common.editTitle", { name: route.name }) : t("routes.add")}
      onSubmit={async (v) => {
        const body = {
          name: v.name,
          description: v.description,
          kind: v.kind,
          strategy: v.strategy,
          stickiness: v.stickiness,
          queue_limit: v.queue_limit ?? 0,
          queue_wait_ms: v.queue_wait_ms ?? 0,
          web_search: v.web_search,
          safety_policy: v.safety_policy || null,
          targets: v.targets
            .filter((x) => (x.type === "route" ? x.route : x.provider && x.model))
            .map((x) => ({ ...(x.type === "route" ? { route: x.route } : { provider: x.provider, model: x.model }), priority: x.priority || undefined, weight: x.weight || undefined })),
        };
        const saved = route ? await api.patch<Route>(`/weir/v1/admin/routes/${enc(route.name)}`, body) : await api.post<Route>("/weir/v1/admin/routes", body);
        if (saved.name !== route?.name) await navigate({ to: "/routes/$name", params: { name: saved.name } });
      }}
    >
      <div className="grid gap-4 sm:grid-cols-[1fr_12rem]">
        <FormField control={form.control} name="name" label={t("routes.modelName")} description={t("routes.modelNameHint")}>
          {(field) => <Input {...field} placeholder="sonnet" />}
        </FormField>
        <FormField control={form.control} name="kind" label={t("routes.kind")}>
          {(field) => <SelectDropdown id={field.id} items={kinds.map((k) => ({ value: k, label: k }))} value={field.value} onChange={field.onChange} disabled={!!route} />}
        </FormField>
      </div>
      <FieldSet className="gap-2">
        <FieldLegend variant="label">{t("routes.targets")}</FieldLegend>
        <div className="grid grid-cols-[6.5rem_1fr_1fr_4.5rem_4.5rem_2.5rem] gap-2 text-xs text-muted-foreground max-sm:hidden" aria-hidden="true">
          <span>{t("routes.targetType")}</span>
          <span>{t("common.provider")}</span>
          <span>{t("routes.upstreamModel")}</span>
          <span>{t("routes.priority")}</span>
          <span>{t("routes.weight")}</span>
        </div>
        {targets.fields.map((f, i) => (
          <TargetRow
            key={f.id}
            control={form.control}
            index={i}
            providers={(providers.data ?? []).map((p) => ({ name: p.name, preset: p.preset, models: p.models }))}
            routes={(routes.data ?? []).map((r) => r.name).filter((n) => n !== name)}
            onRemove={() => targets.remove(i)}
          />
        ))}
        <div>
          <Button type="button" size="sm" variant="outline" onClick={() => targets.append(blankTarget)}>
            <Plus />
            {t("routes.addTarget")}
          </Button>
        </div>
      </FieldSet>
      <Advanced invalid={!!(form.formState.errors.queue_limit || form.formState.errors.queue_wait_ms)} summary={t("common.defaultsOk")}>
        <div className="grid gap-4 sm:grid-cols-2">
          <FormField control={form.control} name="strategy" label={t("routes.strategy")}>
            {(field) => <SelectDropdown id={field.id} items={strategyItems} value={field.value} onChange={field.onChange} />}
          </FormField>
          <FormField control={form.control} name="stickiness" label={t("routes.stickiness")}>
            {(field) => <SelectDropdown id={field.id} items={stickinessItems} value={field.value} onChange={field.onChange} />}
          </FormField>
          <FormField control={form.control} name="queue_limit" label={t("routes.queueLimit")} description={t("routes.queueHint")}>
            {(field) => <Input {...field} type="number" inputMode="numeric" min={0} max={128} />}
          </FormField>
          <FormField control={form.control} name="queue_wait_ms" label={t("routes.queueWait")}>
            {(field) => <Input {...field} type="number" inputMode="numeric" min={0} max={10000} step={100} />}
          </FormField>
        </div>
        <FormField control={form.control} name="web_search" label={t("providers.webSearch")} description={t("routes.webSearchHint")}>
          {(field) => <SelectDropdown id={field.id} items={[{ value: "", label: t("routes.webSearchInherit") }, ...searchModes.map((m) => ({ value: m, label: t(`routes.webSearchModes.${m}`) }))]} value={field.value} onChange={field.onChange} />}
        </FormField>
        <FormField control={form.control} name="safety_policy" label={t("safety.policy")} description={t("routes.safetyHint")}>
          {(field) => <PolicySelect id={field.id} value={field.value} onChange={field.onChange} />}
        </FormField>
        <FormField control={form.control} name="description" label={t("common.description")}>
          {(field) => <Input {...field} />}
        </FormField>
        <p className="text-sm text-muted-foreground">{t("routes.targetsHint")}</p>
      </Advanced>
    </FormDialog>
  );
}

// TargetRow is one target of a route: a provider's model, or another
// route, with its priority and weight.
function TargetRow({ control, index, providers, routes, onRemove }: { control: Control<Values, unknown, z.output<typeof schema>>; index: number; providers: { name: string; preset?: string; models?: string[] }[]; routes: string[]; onRemove: () => void }) {
  const { t } = useTranslation();
  const type = useWatch({ control, name: `targets.${index}.type` });
  const provider = useWatch({ control, name: `targets.${index}.provider` });
  const kind = useWatch({ control, name: "kind" });
  const known = useQuery(presetModelsQuery);
  const model = useWatch({ control, name: `targets.${index}.model` });
  const chosen = providers.find((p) => p.name === provider);
  const offered = providerSuggestions(chosen?.models, known.data ?? [], chosen?.preset, kind);
  const warn = type !== "route" && unlisted(chosen?.models, model);
  return (
    <div className="grid grid-cols-[6.5rem_1fr_1fr_4.5rem_4.5rem_2.5rem] items-start gap-2 max-sm:grid-cols-2">
      <FormField control={control} name={`targets.${index}.type`}>
        {(field) => (
          <SelectDropdown
            id={field.id}
            aria-label={t("routes.targetType")}
            value={field.value}
            onChange={field.onChange}
            items={[
              { value: "model", label: t("common.model") },
              { value: "route", label: t("common.route") },
            ]}
          />
        )}
      </FormField>
      {type === "route" ? (
        <FormField control={control} name={`targets.${index}.route`} className="col-span-2 max-sm:col-span-1">
          {(field) => <ComboboxDropdown id={field.id} aria-label={t("common.route")} placeholder={t("common.route")} value={field.value} onChange={field.onChange} items={routes.map((n) => ({ value: n, label: n }))} />}
        </FormField>
      ) : (
        <>
          <FormField control={control} name={`targets.${index}.provider`}>
            {(field) => <ComboboxDropdown id={field.id} aria-label={t("common.provider")} placeholder={t("common.provider")} value={field.value} onChange={field.onChange} items={providers.map((p) => ({ value: p.name, label: p.name }))} />}
          </FormField>
          <FormField control={control} name={`targets.${index}.model`}>
            {(field) => <ModelInput id={field.id} value={field.value} onChange={field.onChange} items={offered} />}
          </FormField>
        </>
      )}
      <FormField control={control} name={`targets.${index}.priority`}>
        {(field) => <Input {...field} aria-label={t("routes.priority")} inputMode="numeric" placeholder="0" />}
      </FormField>
      <FormField control={control} name={`targets.${index}.weight`}>
        {(field) => <Input {...field} aria-label={t("routes.weight")} inputMode="numeric" placeholder="1" />}
      </FormField>
      <Button type="button" variant="ghost" size="icon" aria-label={t("routes.removeTarget")} onClick={onRemove}>
        <X />
      </Button>
      {warn && <p className="col-span-full -mt-1 text-xs text-warning sm:col-start-3">{t("routes.unlistedModel")}</p>}
    </div>
  );
}

// ModelInput names an upstream model, suggesting the known ones with
// their price and context; any other name is kept as typed.
function ModelInput({ id, value, onChange, items }: { id: string; value: string; onChange: (v: string) => void; items: Suggestion[] }) {
  const { t } = useTranslation();
  return (
    <Autocomplete items={items} value={value} onValueChange={onChange} itemToStringValue={(s: Suggestion) => s.value}>
      <AutocompleteInput id={id} aria-label={t("common.model")} placeholder={t("routes.upstreamModel")} />
      <AutocompleteContent>
        <AutocompleteEmpty>{t("routes.noKnownModel")}</AutocompleteEmpty>
        <AutocompleteList>
          {(s: Suggestion) => (
            <AutocompleteItem key={s.value} value={s}>
              <span>{s.value}</span>
              <span className="ml-auto text-xs text-muted-foreground tabular-nums">{s.detail}</span>
            </AutocompleteItem>
          )}
        </AutocompleteList>
      </AutocompleteContent>
    </Autocomplete>
  );
}
