import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { Input } from "@/components/ui/input";
import { useResetOn } from "@/hooks/use-reset-on";
import { required } from "@/lib/schemas";

const schema = z.object({ name: required });

// RenameDialog changes one name: a project's, a credential's label. It
// opens while target is set.
export function RenameDialog({ target, current, title, label, save, onClose }: { target: unknown; current: string; title: string; label?: string; save: (name: string) => Promise<unknown>; onClose: () => void }) {
  const { t } = useTranslation();
  const form = useForm({ resolver: zodResolver(schema), defaultValues: { name: current } });
  useResetOn(target, (on) => on && form.reset({ name: current }));
  return (
    <FormDialog form={form} open={!!target} onOpenChange={(next) => !next && onClose()} title={title} onSubmit={(v) => save(v.name)}>
      <FormField control={form.control} name="name" label={label ?? t("common.name")}>
        {(field) => <Input {...field} autoFocus />}
      </FormField>
    </FormDialog>
  );
}
