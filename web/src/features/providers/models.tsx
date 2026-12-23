import { zodResolver } from "@hookform/resolvers/zod";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Checkbox } from "@luminyra/console/ui/checkbox";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@luminyra/console/ui/dialog";
import { Input } from "@luminyra/console/ui/input";
import { Spinner } from "@luminyra/console/ui/spinner";
import { useMutation, useQuery } from "@tanstack/react-query";
import { CloudDownload, Pencil, Search, X } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { z } from "zod";

import { TagInput } from "@/components/tag-input";
import { api, type Provider } from "@/lib/api";
import { splitList } from "@/lib/kv";
import { detailOf, matching, picked } from "@/lib/presets";
import { presetModelsQuery } from "@/lib/queries";

const listSchema = z.object({ models: z.string() });

// ProviderModels is the list of models a provider offers: route targets
// are suggested from it, and an empty list allows any model. Models are
// added by hand or picked from what the upstream lists.
export function ProviderModels({ provider, path }: { provider: Provider; path: string }) {
  const { t } = useTranslation();
  const models = provider.models ?? [];
  const [editing, setEditing] = useState(false);
  const [upstream, setUpstream] = useState<string[] | null>(null);
  const form = useForm({ resolver: zodResolver(listSchema), defaultValues: { models: "" } });
  const known = useQuery(presetModelsQuery);
  const listing = useMutation({
    mutationFn: () => api.get<{ models?: { id: string }[] }>(`${path}/models/upstream`),
    meta: { inline: true, invalidates: false },
    onSuccess: (r) => setUpstream([...new Set((r.models ?? []).map((m) => m.id))]),
  });
  const remove = useMutation({
    mutationFn: (model: string) => api.patch(path, { models: models.filter((m) => m !== model) }),
    onSuccess: (_r, model) => toast.success(t("providers.modelRemoved", { model })),
  });
  return (
    <Section
      title={t("providers.models")}
      description={models.length ? `${t("providers.modelsNote")} ${t("providers.modelCount", { count: models.length })}` : t("providers.modelsNote")}
      action={
        <>
          <Button size="sm" variant="outline" disabled={listing.isPending} onClick={() => listing.mutate()}>
            {listing.isPending ? <Spinner data-icon="inline-start" /> : <CloudDownload data-icon="inline-start" />}
            {t("providers.fetchUpstream")}
          </Button>
          <FormDialog
            form={form}
            trigger={
              <Button size="sm" variant="quiet">
                <Pencil data-icon="inline-start" />
                {t("providers.editModels")}
              </Button>
            }
            open={editing}
            onOpenChange={(next) => {
              if (next) form.reset({ models: models.join(", ") });
              setEditing(next);
            }}
            title={t("providers.modelsOf", { name: provider.name })}
            onSubmit={(v) => api.patch(path, { models: splitList(v.models) })}
          >
            <FormField control={form.control} name="models" label={t("providers.models")} description={t("providers.modelsHint")}>
              {(field) => <TagInput id={field.id} value={field.value} onChange={field.onChange} mono aria-invalid={field["aria-invalid"]} />}
            </FormField>
          </FormDialog>
        </>
      }
    >
      <ErrorAlert error={listing.error} />
      {models.length ? (
        <ul className="flex flex-wrap gap-1.5" aria-label={t("providers.models")}>
          {models.map((m) => (
            <li key={m} className="inline-flex h-7 items-center gap-1 rounded-md bg-muted pr-1 pl-2.5 font-mono text-[13px]">
              {m}
              <button type="button" aria-label={t("providers.removeModel", { model: m })} disabled={remove.isPending} className="grid size-5 place-items-center rounded text-muted-foreground outline-ring hover:bg-destructive/10 hover:text-destructive focus-visible:outline-2" onClick={() => remove.mutate(m)}>
                <X className="size-3.5" />
              </button>
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-sm text-muted-foreground">{t("providers.modelsEmpty")}</p>
      )}
      <ModelPicker upstream={upstream} chosen={models} preset={provider.preset} known={known.data ?? []} path={path} onClose={() => setUpstream(null)} />
    </Section>
  );
}

// ModelPicker lists the models the upstream offers, those already chosen
// checked, to pick the provider's list from; models not on the upstream's
// list stay as they are.
function ModelPicker({ upstream, chosen, preset, known, path, onClose }: { upstream: string[] | null; chosen: string[]; preset?: string; known: Parameters<typeof detailOf>[0]; path: string; onClose: () => void }) {
  const { t } = useTranslation();
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  useResetOn(upstream, (list) => {
    setQuery("");
    setSelected(new Set((list ?? []).filter((m) => chosen.includes(m))));
  });
  const all = upstream ?? [];
  const shown = matching(all, query);
  const save = useMutation({
    mutationFn: () => api.patch(path, { models: picked(chosen, all, selected) }),
    meta: { inline: true },
    onSuccess: () => {
      onClose();
      toast.success(t("common.saved"));
    },
  });
  const toggle = (m: string, on: boolean) =>
    setSelected((s) => {
      const next = new Set(s);
      if (on) next.add(m);
      else next.delete(m);
      return next;
    });
  const setShown = (on: boolean) =>
    setSelected((s) => {
      const next = new Set(s);
      for (const m of shown) if (on) next.add(m);
      else next.delete(m);
      return next;
    });
  return (
    <Dialog
      open={upstream !== null}
      onOpenChange={(next) => {
        if (next) save.reset();
        else onClose();
      }}
    >
      <DialogContent className="max-h-[90svh] grid-rows-[auto_auto_minmax(0,1fr)_auto_auto] sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{t("providers.pickModels")}</DialogTitle>
          <DialogDescription>{t("providers.pickNote")}</DialogDescription>
        </DialogHeader>
        <div className="flex flex-wrap items-center gap-2">
          <div className="relative min-w-48 flex-1">
            <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
            <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t("providers.searchModels")} aria-label={t("providers.searchModels")} className="pl-9" />
          </div>
          <Button type="button" size="sm" variant="quiet" disabled={!shown.length} onClick={() => setShown(true)}>
            {t("providers.selectAll")}
          </Button>
          <Button type="button" size="sm" variant="quiet" disabled={!shown.length} onClick={() => setShown(false)}>
            {t("providers.selectNone")}
          </Button>
        </div>
        <div className="-mx-6 min-h-0 overflow-y-auto border-y px-6">
          {all.length === 0 ? (
            <p className="py-6 text-center text-sm text-muted-foreground">{t("providers.noUpstreamModels")}</p>
          ) : shown.length === 0 ? (
            <p className="py-6 text-center text-sm text-muted-foreground">{t("providers.noMatchingModel")}</p>
          ) : (
            <ul className="divide-y">
              {shown.map((m) => {
                const detail = detailOf(known, preset, m);
                return (
                  <li key={m}>
                    <label className="flex cursor-pointer items-center gap-3 py-2 text-sm">
                      <Checkbox checked={selected.has(m)} onCheckedChange={(on) => toggle(m, on)} />
                      <span className="min-w-0 flex-1 truncate font-mono text-[13px]">{m}</span>
                      {chosen.includes(m) && <Badge variant="outline">{t("providers.inList")}</Badge>}
                      {detail && <span className="shrink-0 text-xs text-muted-foreground tabular-nums">{detail}</span>}
                    </label>
                  </li>
                );
              })}
            </ul>
          )}
        </div>
        <ErrorAlert error={save.error} />
        <DialogFooter className="items-center">
          <span className="mr-auto text-sm text-muted-foreground tabular-nums">{t("providers.pickedOf", { count: selected.size, total: all.length })}</span>
          <DialogClose render={<Button variant="ghost" />}>{t("common.cancel")}</DialogClose>
          <Button type="button" disabled={save.isPending} onClick={() => save.mutate()}>
            {save.isPending && <Spinner />}
            {t("common.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
