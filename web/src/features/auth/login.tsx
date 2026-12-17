import { zodResolver } from "@hookform/resolvers/zod";
import { LogIn } from "lucide-react";
import { motion } from "motion/react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ErrorAlert } from "@/components/error-alert";
import { FormField } from "@/components/form-field";
import { Logo } from "@/components/logo";
import { ease } from "@/components/motion";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";

const schema = z.object({
  token: z.string().trim().min(1),
  remember: z.boolean(),
});

export type Credentials = z.output<typeof schema>;

// Login asks for a weir key or a ward access token, beside weir's cover.
export function Login({ error, pending, onSubmit }: { error?: string; pending: boolean; onSubmit: (credentials: Credentials) => void }) {
  const { t } = useTranslation();
  const form = useForm({ resolver: zodResolver(schema), defaultValues: { token: "", remember: false } });
  return (
    <div className="grid min-h-svh lg:grid-cols-[1.1fr_1fr]">
      <title>{`${t("login.title")} · weir`}</title>
      <aside className="relative hidden overflow-hidden bg-muted lg:block" aria-hidden="true">
        <motion.img src={`${import.meta.env.BASE_URL}cover.webp`} alt="" className="absolute inset-0 size-full object-cover" initial={{ opacity: 0, scale: 1.04 }} animate={{ opacity: 1, scale: 1 }} transition={{ duration: 0.9, ease }} />
        <div className="absolute inset-x-0 bottom-0 bg-gradient-to-t from-[#17262a]/65 to-transparent p-10 pt-32 text-white">
          <p className="text-title">weir</p>
          <p className="mt-1 max-w-sm text-[15px] text-white/90">{t("login.pitch")}</p>
        </div>
      </aside>
      <div className="flex items-center justify-center px-4 py-10">
        <motion.form initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.24 }} noValidate className="flex w-full max-w-sm flex-col gap-6" onSubmit={form.handleSubmit(onSubmit)}>
          <div className="flex flex-col items-start gap-4">
            <Logo className="size-10" />
            <div>
              <h1 className="text-title">{t("login.title")}</h1>
              <p className="mt-1 text-sm text-muted-foreground">{t("login.description")}</p>
            </div>
          </div>
          <FieldGroup className="gap-5">
            <FormField control={form.control} name="token" label={t("login.token")}>
              {(field) => <Input {...field} type="password" autoComplete="current-password" autoFocus placeholder="weir_…" />}
            </FormField>
            <FormField control={form.control} name="remember">
              {({ value, onChange, id }) => (
                <Field orientation="horizontal">
                  <Switch id={id} checked={value} onCheckedChange={onChange} />
                  <FieldLabel htmlFor={id}>{t("login.remember")}</FieldLabel>
                </Field>
              )}
            </FormField>
            <ErrorAlert error={error} />
            <Button type="submit" disabled={pending}>
              {pending ? <Spinner data-icon="inline-start" /> : <LogIn data-icon="inline-start" />}
              {t("login.submit")}
            </Button>
          </FieldGroup>
        </motion.form>
      </div>
    </div>
  );
}
