import { zodResolver } from "@hookform/resolvers/zod";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { useQuery } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Advanced } from "@/components/advanced";
import { DatePicker } from "@/components/date-picker";
import { TagInput } from "@/components/tag-input";
import { useSession } from "@/context/session";
import { api, type KeyOptions, type Me } from "@/lib/api";
import { toDay } from "@/lib/format";
import { qk } from "@/lib/query-keys";
import { list, whole } from "@/lib/schemas";
import { organizations, ward } from "@/lib/ward";

const schema = z.object({ name: z.string().trim(), organization: z.string(), expires: z.string(), allowed: list, rpm: whole(), tpm: whole() });

type Values = z.input<typeof schema>;

// CreateKey makes a key of the member's own and shows its secret once.
// Someone signed in at ward picks which of their organizations the key is
// for; weir puts it in the project that stands for it.
export function CreateKey({ onCreated }: { onCreated: (secret: string) => void }) {
  const { t } = useTranslation();
  const { me, admin, atWard, update } = useSession();
  const [open, setOpen] = useState(false);
  const options = useQuery({ queryKey: qk.meKeyOptions(), queryFn: () => api.get<KeyOptions>("/weir/v1/me/key-options"), enabled: open });
  const orgs = useQuery({ queryKey: qk.meOrganizations(), queryFn: organizations, enabled: open && atWard });
  const current = me.ward?.organization_id ?? "";
  const blank: Values = { name: "", organization: current, expires: "", allowed: "", rpm: "", tpm: "" };
  const form = useForm({ resolver: zodResolver(schema), defaultValues: blank });
  // A member may lower the default rates, not raise them. Without a
  // default of requests, weir takes no limit of their own.
  const rpm = options.data?.default_rpm ?? 0;
  const tpm = options.data?.default_tpm ?? 0;
  const hint = (max: number) => (max && !admin ? t("forms.atMost", { max }) : undefined);
  const { errors } = form.formState;
  return (
    <FormDialog
      form={form}
      trigger={
        <Button size="sm">
          <Plus data-icon="inline-start" />
          {t("keys.create")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset(blank);
        setOpen(next);
      }}
      title={t("keys.create")}
      submitLabel={t("common.create")}
      done={null}
      onSubmit={async (v) => {
        if (v.organization !== current) {
          await ward.actFor(v.organization);
          update(await api.get<Me>("/weir/v1/me"));
        }
        const body: Record<string, unknown> = { name: v.name };
        if (v.allowed.length) body.allowed = v.allowed;
        if (v.rpm) body.rpm = v.rpm;
        if (v.tpm) body.tpm = v.tpm;
        // A key expires at the end of its last day, in the member's time.
        if (v.expires) body.expires_at = new Date(`${v.expires}T23:59:59`).toISOString();
        onCreated((await api.post<{ key: string }>("/weir/v1/me/keys", body)).key);
      }}
    >
      <FormField control={form.control} name="name" label={t("common.name")}>
        {(field) => <Input {...field} placeholder="laptop" />}
      </FormField>
      {(!!orgs.data?.length || current) && (
        <FormField control={form.control} name="organization" label={t("me.organization")} description={t("me.organizationHint")}>
          {(field) => (
            <SelectDropdown
              id={field.id}
              value={field.value}
              onChange={field.onChange}
              items={[{ value: "", label: t("me.personal") }, ...(orgs.data ?? (current ? [{ id: current, name: current }] : [])).map((o) => ({ value: o.id, label: o.name }))]}
            />
          )}
        </FormField>
      )}
      <ErrorAlert error={options.error ?? orgs.error} />
      <FormField control={form.control} name="allowed" label={t("keys.allowedModels")} description={t("me.allowedHint")}>
        {(field) => <TagInput id={field.id} value={field.value} onChange={field.onChange} mono placeholder={t("keys.allowedPlaceholder")} suggestions={(options.data?.models ?? []).map((value) => ({ value }))} />}
      </FormField>
      <Advanced invalid={!!(errors.rpm || errors.tpm)} summary={t("me.advancedSummary")}>
        <FormField control={form.control} name="expires" label={t("keys.expiresAt")}>
          {(field) => <DatePicker id={field.id} value={field.value} onChange={field.onChange} from={toDay(new Date())} clearable placeholder={t("keys.neverExpires")} />}
        </FormField>
        <div className="grid gap-4 sm:grid-cols-2">
          {(admin || rpm > 0) && (
            <FormField control={form.control} name="rpm" label={t("keys.rpm")} description={hint(rpm)}>
              {(field) => <Input {...field} inputMode="numeric" placeholder={rpm ? String(rpm) : t("common.unlimited")} />}
            </FormField>
          )}
          <FormField control={form.control} name="tpm" label={t("keys.tpm")} description={hint(tpm)}>
            {(field) => <Input {...field} inputMode="numeric" placeholder={tpm ? String(tpm) : t("common.unlimited")} />}
          </FormField>
        </div>
      </Advanced>
    </FormDialog>
  );
}
