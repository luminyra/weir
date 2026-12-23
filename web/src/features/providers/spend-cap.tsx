import { zodResolver } from "@hookform/resolvers/zod";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { useMutation } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { type Control, type FieldValues, type Path, useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { z } from "zod";

import { Meter, MeterLabel } from "@/components/ui/meter";
import { api, type Credential, enc, type SpendCap } from "@/lib/api";
import { amount, duration } from "@/lib/credential";
import { money, when } from "@/lib/format";
import { required } from "@/lib/schemas";

import { isWindow, useWindowName, windows } from "../budgets/limits";

// custom is the window item for a duration of one's own, typed beside it.
const custom = "custom";

// The fields of a spend cap in a form: an amount, empty for none, and a
// window, named or custom with its duration.
export const capShape = { cap_amount: amount, cap_window: z.string(), cap_duration: duration };

export interface CapValues {
  cap_amount: string;
  cap_window: string;
  cap_duration: string;
}

// capValues fills a cap's fields from a credential's cap.
export function capValues(cap?: SpendCap): CapValues {
  if (!cap) return { cap_amount: "", cap_window: "month", cap_duration: "" };
  return isWindow(cap.window) ? { cap_amount: cap.amount, cap_window: cap.window, cap_duration: "" } : { cap_amount: cap.amount, cap_window: custom, cap_duration: cap.window };
}

// checkCap asks for a custom window's duration when a cap is set.
export function checkCap(v: CapValues, ctx: z.RefinementCtx) {
  if (!v.cap_amount || v.cap_window !== custom) return;
  const d = required.safeParse(v.cap_duration);
  if (!d.success) ctx.addIssue({ code: "custom", path: ["cap_duration"], message: d.error.issues[0].message });
}

// capOf is the cap the fields set, or null for none.
export function capOf(v: CapValues): SpendCap | null {
  if (!v.cap_amount) return null;
  return { amount: v.cap_amount, window: v.cap_window === custom ? v.cap_duration : v.cap_window };
}

// CapFields are a cap's amount and window in a form whose values hold
// capShape's fields.
export function CapFields<T extends FieldValues & CapValues>({ control, label }: { control: Control<T, unknown, unknown>; label?: string }) {
  const { t } = useTranslation();
  const windowName = useWindowName();
  const window = useWatch({ control, name: "cap_window" as Path<T> }) as string;
  const items = [...windows.map((w) => ({ value: w, label: windowName(w) })), { value: custom, label: t("budgets.otherDuration") }];
  return (
    <div className="grid items-start gap-2 sm:grid-cols-2">
      <FormField control={control} name={"cap_amount" as Path<T>} label={label ?? t("providers.capAmount")}>
        {(field) => <Input {...field} inputMode="decimal" placeholder={t("common.unlimited")} />}
      </FormField>
      <div className={window === custom ? "grid grid-cols-2 items-start gap-2" : undefined}>
        <FormField control={control} name={"cap_window" as Path<T>} label={t("budgets.window")}>
          {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={items} />}
        </FormField>
        {window === custom && (
          <FormField control={control} name={"cap_duration" as Path<T>} label={t("budgets.duration")}>
            {(field) => <Input {...field} placeholder="5h" />}
          </FormField>
        )}
      </div>
    </div>
  );
}

// CapCell shows a credential's spend cap in its row: what it has spent
// of it in the window, and whether it is paused until the window ends.
// Clicking it edits the cap.
export function CapCell({ credential: c, onEdit }: { credential: Credential; onEdit: () => void }) {
  const { t } = useTranslation();
  const windowName = useWindowName();
  const cap = c.spend_cap;
  if (!cap)
    return (
      <Button size="xs" variant="quiet" aria-label={t("providers.capOf", { label: c.label })} onClick={onEdit}>
        {t("common.unlimited")}
      </Button>
    );
  return (
    <button type="button" aria-label={t("providers.capOf", { label: c.label })} onClick={onEdit} className="flex w-full max-w-44 min-w-32 flex-col gap-1.5 rounded-md p-1 text-left outline-ring hover:bg-muted focus-visible:outline-2">
      <Meter value={Number(c.spent ?? 0)} max={Number(cap.amount)} className="w-full min-w-0">
        <MeterLabel>
          <span className="truncate">
            {money(c.spent ?? "0")} / {money(cap.amount)} · {windowName(cap.window)}
          </span>
        </MeterLabel>
      </Meter>
      {c.capped_until && (
        <span className="flex flex-wrap items-center gap-1.5">
          <Badge variant="destructive">{t("providers.capReached")}</Badge>
          <span className="text-xs text-muted-foreground">{t("providers.capResumes", { when: when(c.capped_until) })}</span>
        </span>
      )}
    </button>
  );
}

const capSchema = z.object(capShape).superRefine(checkCap);

// CapDialog sets or removes a credential's spend cap.
export function CapDialog({ credential, base, onClose }: { credential: Credential | null; base: string; onClose: () => void }) {
  const { t } = useTranslation();
  const form = useForm({ resolver: zodResolver(capSchema), defaultValues: capValues() });
  useResetOn(credential, (c) => c && form.reset(capValues(c.spend_cap)));
  const path = `${base}/${enc(credential?.label ?? "")}`;
  const clear = useMutation({
    mutationFn: () => api.patch(path, { spend_cap: null }),
    onSuccess: () => {
      onClose();
      toast.success(t("providers.capRemoved"));
    },
  });
  return (
    <FormDialog form={form} open={credential !== null} onOpenChange={(next) => !next && onClose()} title={t("providers.capOf", { label: credential?.label ?? "" })} description={t("providers.capNote")} onSubmit={(v) => api.patch(path, { spend_cap: capOf(v) })}>
      <CapFields control={form.control} />
      {credential?.spend_cap && (
        <div>
          <Button type="button" size="sm" variant="quietDanger" disabled={clear.isPending} onClick={() => clear.mutate()}>
            <Trash2 data-icon="inline-start" />
            {t("providers.removeCap")}
          </Button>
        </div>
      )}
    </FormDialog>
  );
}
