import { zodResolver } from "@hookform/resolvers/zod";
import { KeyRound, LockKeyhole, LogIn } from "lucide-react";
import { motion } from "motion/react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ErrorAlert } from "@/components/error-alert";
import { FormField } from "@/components/form-field";
import { Logo } from "@/components/logo";
import { ease } from "@/components/motion";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel, FieldSeparator } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";

const schema = z.object({
  token: z.string().trim(),
  name: z.string().trim(),
  password: z.string(),
  remember: z.boolean(),
});

export type Credentials = z.output<typeof schema>;

type Mode = "ward" | "password" | "key";

const ways = {
  ward: { icon: LogIn, label: "login.withWard" },
  password: { icon: LockKeyhole, label: "login.byPassword" },
  key: { icon: KeyRound, label: "login.byKey" },
} as const;

// Login shows without ward, or when a sign-in there did not work out or was
// passed by. It signs in at ward when weir names one, with a member's password, or
// with a key, which every weir takes: it is how the first admin gets in.
export function Login({ ward, loading, passwordAvailable, error, pending, wardPending, onSubmit, onWard }: { ward: boolean; loading: boolean; passwordAvailable: boolean; error?: string; pending: boolean; wardPending: boolean; onSubmit: (credentials: Credentials) => void; onWard: () => void }) {
  const { t } = useTranslation();
  const modes: Mode[] = [...(ward ? (["ward"] as const) : []), ...(passwordAvailable ? (["password"] as const) : []), "key"];
  const [picked, setPicked] = useState<Mode | null>(null);
  const mode = picked && modes.includes(picked) ? picked : modes[0];
  const keyMode = mode === "key";
  const form = useForm({ resolver: zodResolver(schema.refine((v) => keyMode ? !!v.token : !!v.name && !!v.password, { path: [keyMode ? "token" : "password"], message: t("login.required") })), defaultValues: { token: "", name: "", password: "", remember: false } });
  return (
    <div className="grid min-h-svh lg:grid-cols-[1.1fr_1fr]">
      <title>{`${t("login.title")} · weir`}</title>
      <aside className="relative hidden overflow-hidden bg-muted lg:block" aria-hidden="true">
        <motion.img src={`${import.meta.env.BASE_URL}cover.webp`} alt="" className="absolute inset-0 size-full object-cover" initial={{ opacity: 0, scale: 1.04 }} animate={{ opacity: 1, scale: 1 }} transition={{ duration: 0.9, ease }} />
        <div className="absolute inset-x-0 bottom-0 bg-gradient-to-t from-[#1f1d18]/70 to-transparent p-10 pt-32 text-white">
          <p className="text-title">weir</p>
          <p className="mt-1 max-w-sm text-[15px] text-white/90">{t("login.pitch")}</p>
        </div>
      </aside>
      <div className="flex items-center justify-center px-4 py-10">
        <motion.form initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.24 }} noValidate className="flex w-full max-w-md flex-col gap-6 rounded-2xl bg-card p-8 shadow-soft ring-1 ring-border sm:p-10" onSubmit={form.handleSubmit(onSubmit)}>
          <div className="flex flex-col items-start gap-4">
            <Logo className="size-10" />
            <div>
              <h1 className="text-title">{t("login.title")}</h1>
              <p className="mt-1 text-sm text-muted-foreground">{t(mode === "ward" ? "login.wardHint" : keyMode ? "login.description" : "login.accountHint")}</p>
            </div>
          </div>
          {loading ? (
            <Skeleton className="h-9 w-full" />
          ) : (
            <FieldGroup className="gap-5">
              {mode === "password" && (
                <>
                  <FormField control={form.control} name="name" label={t("login.name")}>
                    {(field) => <Input {...field} autoComplete="username" autoFocus />}
                  </FormField>
                  <FormField control={form.control} name="password" label={t("login.password")}>
                    {(field) => <Input {...field} type="password" autoComplete="current-password" />}
                  </FormField>
                </>
              )}
              {keyMode && (
                <FormField control={form.control} name="token" label={t("login.token")}>
                  {(field) => <Input {...field} type="password" autoComplete="current-password" autoFocus placeholder="weir_…" />}
                </FormField>
              )}
              {mode !== "ward" && (
                <FormField control={form.control} name="remember">
                  {({ value, onChange, id }) => (
                    <Field orientation="horizontal">
                      <Switch id={id} checked={value} onCheckedChange={onChange} />
                      <FieldLabel htmlFor={id}>{t("login.remember")}</FieldLabel>
                    </Field>
                  )}
                </FormField>
              )}
              <ErrorAlert error={error} />
              {mode === "ward" ? (
                <Button type="button" autoFocus disabled={wardPending} onClick={onWard}>
                  {wardPending ? <Spinner data-icon="inline-start" /> : <LogIn data-icon="inline-start" />}
                  {t("login.withWard")}
                </Button>
              ) : (
                <Button type="submit" disabled={pending}>
                  {pending ? <Spinner data-icon="inline-start" /> : <LogIn data-icon="inline-start" />}
                  {t("login.submit")}
                </Button>
              )}
              {modes.length > 1 && <FieldSeparator>{t("login.or")}</FieldSeparator>}
              {modes
                .filter((m) => m !== mode)
                .map((m) => {
                  const { icon: Icon, label } = ways[m];
                  return (
                    <Button key={m} variant="ghost" type="button" disabled={pending || wardPending} onClick={() => { form.reset(); setPicked(m); }}>
                      <Icon data-icon="inline-start" />
                      {t(label)}
                    </Button>
                  );
                })}
            </FieldGroup>
          )}
        </motion.form>
      </div>
    </div>
  );
}
