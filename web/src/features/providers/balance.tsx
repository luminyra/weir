import { zodResolver } from "@hookform/resolvers/zod";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { useMutation } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { z } from "zod";

import { api, type Balance, type Credential, enc } from "@/lib/api";
import { amount } from "@/lib/credential";
import { when } from "@/lib/format";
import { required } from "@/lib/schemas";

const currencies = ["USD", "CNY"];

const balanceSchema = z.object({ amount: required.pipe(amount), currency: z.string(), low: amount });

interface BalanceValues {
  amount: string;
  currency: string;
  low: string;
}

function balanceValues(b?: Balance): BalanceValues {
  return { amount: b?.amount ?? "", currency: b?.currency ?? "USD", low: b?.low ?? "" };
}

// BalanceDialog sets what a credential's account has left, for a vendor
// whose balance weir cannot read: weir subtracts what the credential
// spends from then on and alerts under the low mark.
export function BalanceDialog({ credential, base, onClose }: { credential: Credential | null; base: string; onClose: () => void }) {
  const { t } = useTranslation();
  const form = useForm({ resolver: zodResolver(balanceSchema), defaultValues: balanceValues() });
  useResetOn(credential, (c) => c && form.reset(balanceValues(c.balance)));
  const path = `${base}/${enc(credential?.label ?? "")}`;
  const clear = useMutation({
    mutationFn: () => api.patch(path, { balance: null }),
    onSuccess: () => {
      onClose();
      toast.success(t("providers.balanceRemoved"));
    },
  });
  const since = credential?.balance?.since;
  return (
    <FormDialog
      form={form}
      open={credential !== null}
      onOpenChange={(next) => !next && onClose()}
      title={t("providers.balanceOf", { label: credential?.label ?? "" })}
      description={t("providers.balanceNote")}
      onSubmit={(v) => api.patch(path, { balance: { amount: v.amount, currency: v.currency, ...(v.low ? { low: v.low } : {}) } })}
    >
      <div className="grid items-start gap-2 sm:grid-cols-2">
        <FormField control={form.control} name="amount" label={t("providers.balanceAmount")}>
          {(field) => <Input {...field} inputMode="decimal" placeholder="100" />}
        </FormField>
        <FormField control={form.control} name="currency" label={t("providers.currency")}>
          {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={currencies.map((c) => ({ value: c, label: c }))} />}
        </FormField>
      </div>
      <FormField control={form.control} name="low" label={t("providers.lowBalance")} description={t("providers.lowBalanceNote")}>
        {(field) => <Input {...field} inputMode="decimal" placeholder={t("common.none")} />}
      </FormField>
      {since && <p className="text-xs text-muted-foreground">{t("providers.balanceSince", { when: when(since) })}</p>}
      {credential?.balance && (
        <div>
          <Button type="button" size="sm" variant="quietDanger" disabled={clear.isPending} onClick={() => clear.mutate()}>
            <Trash2 data-icon="inline-start" />
            {t("providers.removeBalance")}
          </Button>
        </div>
      )}
    </FormDialog>
  );
}
