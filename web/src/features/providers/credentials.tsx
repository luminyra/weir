import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { columns } from "@luminyra/console/lib/table";
import { Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@luminyra/console/ui/dropdown-menu";
import { Input } from "@luminyra/console/ui/input";
import { useMutation } from "@tanstack/react-query";
import { Ban, CircleDollarSign, Ellipsis, Wallet, KeyRound, Pencil, Plus, Power, Timer, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Advanced } from "@/components/advanced";
import { CredentialInput } from "@/components/credential-input";
import { InlineDecimal } from "@/components/inline-decimal";
import { InlineNumber } from "@/components/inline-number";
import { RenameDialog } from "@/components/rename-dialog";
import { api, type Credential, enc, type Provider } from "@/lib/api";
import { isRate, rate } from "@/lib/credential";
import { required, whole } from "@/lib/schemas";

import { BalanceDialog } from "./balance";
import { BrowserLink } from "./browser-link";
import { GrokLink } from "./grok-link";
import { CapCell, CapDialog, CapFields, capOf, capShape, capValues, checkCap } from "./spend-cap";

const credentialSchema = z.object({ label: required, secret: z.string(), weight: whole(), max_concurrency: whole(), min_interval_ms: whole(), search_min_interval_ms: whole(), price_rate: rate, ...capShape }).superRefine(checkCap);
const searchSchema = z.object({ search_min_interval_ms: whole(3600000) });
const secretSchema = z.object({ secret: required });

// Credentials is a provider's credential pool.
export function Credentials({ provider, path, platform }: { provider: Provider; path: string; platform?: string }) {
  const { t } = useTranslation();
  const claude = provider.preset === "claude-oauth";
  const grok = provider.preset === "grok-oauth";
  const linked = claude || provider.preset === "chatgpt-plan";
  const base = `${path}/credentials`;
  const [adding, setAdding] = useState(false);
  const [rotating, setRotating] = useState<Credential | null>(null);
  const [removing, setRemoving] = useState<Credential | null>(null);
  const [relabeling, setRelabeling] = useState<Credential | null>(null);
  const [capping, setCapping] = useState<Credential | null>(null);
  const [balancing, setBalancing] = useState<Credential | null>(null);
  const [pacing, setPacing] = useState<Credential | null>(null);
  const update = useMutation({ mutationFn: ({ c, patch }: { c: Credential; patch: Record<string, unknown> }) => api.patch(`${base}/${enc(c.label)}`, patch) });
  const save = (c: Credential, patch: Record<string, unknown>) => update.mutateAsync({ c, patch });
  const addForm = useForm({ resolver: zodResolver(credentialSchema), defaultValues: { label: "", secret: "", weight: "", max_concurrency: "", min_interval_ms: "", search_min_interval_ms: "", price_rate: "", ...capValues() } });
  const searchForm = useForm({ resolver: zodResolver(searchSchema), defaultValues: { search_min_interval_ms: "" } });
  const secretForm = useForm({ resolver: zodResolver(secretSchema), defaultValues: { secret: "" } });
  const col = columns<Credential>();
  const cols = col.columns([
    col.accessor("label", {
      header: t("providers.label"),
      cell: ({ row: { original: c } }) => (
        <span className="flex flex-col items-start gap-1">
          <span className="font-medium whitespace-nowrap">{c.label}</span>
          {c.disabled && (
            <Badge variant="destructive" className="lg:hidden">
              {c.disabled_by === "auto" ? t("providers.refused") : t("common.off")}
            </Badge>
          )}
        </span>
      ),
    }),
    col.display({ id: "weight", header: t("providers.weight"), cell: ({ row: { original: c } }) => <InlineNumber label={t("providers.weight")} value={c.weight ?? 0} save={(weight) => save(c, { weight })} /> }),
    col.display({ id: "concurrency", header: t("common.concurrency"), cell: ({ row: { original: c } }) => <InlineNumber zero={t("common.unlimited")} label={t("common.concurrencyLimit")} value={c.max_concurrency} save={(max_concurrency) => save(c, { max_concurrency })} /> }),
    col.display({ id: "interval", header: t("providers.minInterval"), meta: { className: "@max-[56rem]/table:hidden" }, cell: ({ row: { original: c } }) => <InlineNumber label={t("providers.minInterval")} value={c.min_interval_ms} max={3600000} save={(min_interval_ms) => save(c, { min_interval_ms })} /> }),
    col.display({ id: "searchInterval", header: t("providers.searchInterval"), meta: { className: "@max-[80rem]/table:hidden" }, cell: ({ row: { original: c } }) => <InlineNumber label={t("providers.searchInterval")} value={c.search_min_interval_ms} max={3600000} save={(search_min_interval_ms) => save(c, { search_min_interval_ms })} /> }),
    col.display({ id: "priceRate", header: t("providers.priceRate"), meta: { className: "@max-3xl/table:hidden" }, cell: ({ row: { original: c } }) => <InlineDecimal label={t("providers.priceRate")} value={c.price_rate ?? ""} placeholder="1×" suffix="×" valid={isRate} save={(price_rate) => save(c, { price_rate })} /> }),
    col.display({ id: "spendCap", meta: { wide: true }, header: t("providers.spendCap"), cell: ({ row: { original: c } }) => <CapCell credential={c} onEdit={() => setCapping(c)} /> }),
    col.display({
      id: "state",
      header: t("common.state"),
      meta: { className: "max-lg:hidden" },
      cell: ({ row: { original: c } }) =>
        c.disabled ? (
          <span className="flex flex-wrap items-center gap-2">
            <Badge variant="destructive">{c.disabled_by === "auto" ? t("providers.refused") : t("common.off")}</Badge>
            <span className="text-xs text-muted-foreground">{c.disabled_reason}</span>
          </span>
        ) : (
          <Badge variant="success">{t("common.on")}</Badge>
        ),
    }),
    col.display({
      id: "actions",
      header: () => <span className="sr-only">{t("common.actions")}</span>,
      meta: { align: "right" },
      cell: ({ row: { original: c } }) => (
        <DropdownMenu>
          <DropdownMenuTrigger render={<Button size="icon-sm" variant="ghost" aria-label={t("providers.credentialActions", { label: c.label })} />}>
            <Ellipsis />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-44">
            <DropdownMenuGroup>
              <DropdownMenuItem onClick={() => void save(c, { disabled: !c.disabled })}>
                {c.disabled ? <Power /> : <Ban />}
                {c.disabled ? t("common.turnOn") : t("common.turnOff")}
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => setCapping(c)}>
                <CircleDollarSign />
                {t("providers.editCap")}
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => setBalancing(c)}>
                <Wallet />
                {t("providers.editBalance")}
              </DropdownMenuItem>
              <DropdownMenuItem
                onClick={() => {
                  searchForm.reset({ search_min_interval_ms: String(c.search_min_interval_ms ?? 0) });
                  setPacing(c);
                }}
              >
                <Timer />
                {t("providers.editSearchInterval")}
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => setRelabeling(c)}>
                <Pencil />
                {t("common.rename")}
              </DropdownMenuItem>
              {!linked && !grok && (
                <DropdownMenuItem
                  onClick={() => {
                    secretForm.reset({ secret: "" });
                    setRotating(c);
                  }}
                >
                  <KeyRound />
                  {t("providers.replaceSecret")}
                </DropdownMenuItem>
              )}
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              <DropdownMenuItem variant="destructive" onClick={() => setRemoving(c)}>
                <Trash2 />
                {t("common.remove")}
              </DropdownMenuItem>
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      ),
    }),
  ]);
  return (
    <Section
      flush
      title={claude ? t("providers.claudeAccount") : linked ? t("providers.chatGPTAccount") : grok ? t("providers.grokAccount") : t("providers.pool")}
      description={claude ? t("providers.claudeNote") : linked ? t("providers.poolChatGPT") : grok ? t("providers.grokNote") : t("providers.poolNote")}
      action={
        linked ? (
          <BrowserLink path={path} claude={claude} />
        ) : grok ? (
          <GrokLink path={path} />
        ) : (
          <FormDialog
            form={addForm}
            trigger={
              <Button size="sm" variant="outline">
                <Plus data-icon="inline-start" />
                {t("providers.addCredential")}
              </Button>
            }
            open={adding}
            onOpenChange={(next) => {
              if (next) addForm.reset();
              setAdding(next);
            }}
            title={t("providers.addCredential")}
            submitLabel={t("common.add")}
            done={t("providers.credentialAdded")}
            onSubmit={(v) => api.post(base, { label: v.label, secret: v.secret, ...(v.weight !== undefined ? { weight: v.weight } : {}), max_concurrency: v.max_concurrency ?? 0, min_interval_ms: v.min_interval_ms ?? 0, search_min_interval_ms: v.search_min_interval_ms ?? 0, ...(v.price_rate ? { price_rate: v.price_rate } : {}), ...(capOf(v) ? { spend_cap: capOf(v) } : {}) })}
          >
            <FormField control={addForm.control} name="label" label={t("providers.label")}>
              {(field) => <Input {...field} placeholder="team-b" />}
            </FormField>
            <FormField control={addForm.control} name="secret" label={t("providers.secret")}>
              {(field) => <CredentialInput platform={platform} id={field.id} value={field.value} onChange={field.onChange} invalid={field["aria-invalid"]} />}
            </FormField>
            <FormField control={addForm.control} name="weight" label={t("providers.weight")} description={t("providers.weightHint")}>
              {(field) => <Input {...field} inputMode="numeric" />}
            </FormField>
            <FormField control={addForm.control} name="max_concurrency" label={t("common.concurrency")} description={t("providers.concurrencyHint")}>
              {(field) => <Input {...field} inputMode="numeric" placeholder="0" />}
            </FormField>
            <FormField control={addForm.control} name="min_interval_ms" label={t("providers.minInterval")} description={t("providers.minIntervalHint")}>
              {(field) => <Input {...field} inputMode="numeric" placeholder="0" />}
            </FormField>
            <Advanced invalid={!!(addForm.formState.errors.search_min_interval_ms || addForm.formState.errors.price_rate || addForm.formState.errors.cap_amount || addForm.formState.errors.cap_duration)}>
              <FormField control={addForm.control} name="search_min_interval_ms" label={t("providers.searchInterval")} description={t("providers.searchIntervalHint")}>
                {(field) => <Input {...field} inputMode="numeric" placeholder="0" />}
              </FormField>
              <FormField control={addForm.control} name="price_rate" label={t("providers.priceRate")} description={t("providers.priceRateHint")}>
                {(field) => <Input {...field} inputMode="decimal" placeholder="1" />}
              </FormField>
              <div className="flex flex-col gap-2">
                <CapFields control={addForm.control} label={t("providers.spendCap")} />
                <p className="text-sm text-muted-foreground">{t("providers.spendCapHint")}</p>
              </div>
            </Advanced>
          </FormDialog>
        )
      }
    >
      <DataTable columns={cols} rowId={(c) => c.id} data={provider.credentials ?? []} empty={linked || grok ? t("providers.noAccounts") : t("providers.noCredentials")} />
      <FormDialog
        form={secretForm}
        open={rotating !== null}
        onOpenChange={(next) => !next && setRotating(null)}
        title={t("providers.replaceSecretOf", { label: rotating?.label ?? "" })}
        description={t("providers.replaceSecretNote")}
        onSubmit={(v) => api.patch(`${base}/${enc(rotating?.label ?? "")}`, v)}
      >
        <FormField control={secretForm.control} name="secret" label={t("providers.newSecret")}>
          {(field) => <CredentialInput platform={platform} id={field.id} value={field.value} onChange={field.onChange} invalid={field["aria-invalid"]} />}
        </FormField>
      </FormDialog>
      <CapDialog credential={capping} base={base} onClose={() => setCapping(null)} />
      <BalanceDialog credential={balancing} base={base} onClose={() => setBalancing(null)} />
      <FormDialog form={searchForm} open={pacing !== null} onOpenChange={(next) => !next && setPacing(null)} title={t("providers.searchIntervalOf", { label: pacing?.label ?? "" })} onSubmit={(v) => api.patch(`${base}/${enc(pacing?.label ?? "")}`, { search_min_interval_ms: v.search_min_interval_ms ?? 0 })}>
        <FormField control={searchForm.control} name="search_min_interval_ms" label={t("providers.searchInterval")} description={t("providers.searchIntervalHint")}>
          {(field) => <Input {...field} inputMode="numeric" placeholder="0" />}
        </FormField>
      </FormDialog>
      <RenameDialog target={relabeling} current={relabeling?.label ?? ""} label={t("providers.label")} title={t("common.renameTitle", { name: relabeling?.label ?? "" })} save={(label) => api.patch(`${base}/${enc(relabeling!.label)}`, { label })} onClose={() => setRelabeling(null)} />
      <ConfirmDialog
        open={removing !== null}
        onOpenChange={(next) => !next && setRemoving(null)}
        description={t("providers.removeCredential", { label: removing?.label ?? "" })}
        confirmLabel={t("common.remove")}
        onConfirm={() => api.del(`${base}/${enc(removing?.label ?? "")}`)}
      />
    </Section>
  );
}
