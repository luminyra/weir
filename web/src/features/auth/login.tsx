import { zodResolver } from "@hookform/resolvers/zod";
import { KeyRound, LockKeyhole, LogIn } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ErrorAlert } from "@/components/error-alert";
import { FormField } from "@/components/form-field";
import { passButton, passError, passForm, passHint, passInput, passOther, PassPage } from "@/components/pass-page";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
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
    <PassPage title={t("login.title")}>
      <div>
        <h1 className="text-title md:text-[2.75rem] md:leading-tight">{t("login.title")}</h1>
        <p className={`mt-2 ${passHint}`}>{t(mode === "ward" ? "login.wardHint" : keyMode ? "login.description" : "login.accountHint")}</p>
      </div>
      <form noValidate className={passForm} onSubmit={form.handleSubmit(onSubmit)}>
        {loading ? (
          <Skeleton className="h-13 w-full rounded-xl bg-white/20" />
        ) : (
          <FieldGroup className="gap-5">
            {mode === "password" && (
              <>
                <FormField control={form.control} name="name" label={t("login.name")}>
                  {(field) => <Input {...field} className={passInput} autoComplete="username" autoFocus />}
                </FormField>
                <FormField control={form.control} name="password" label={t("login.password")}>
                  {(field) => <Input {...field} className={passInput} type="password" autoComplete="current-password" />}
                </FormField>
              </>
            )}
            {keyMode && (
              <FormField control={form.control} name="token" label={t("login.token")}>
                {(field) => <Input {...field} className={passInput} type="password" autoComplete="current-password" autoFocus placeholder="weir_…" />}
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
            <ErrorAlert error={error} className={passError} />
            {mode === "ward" ? (
              <Button className={passButton} type="button" autoFocus disabled={wardPending} onClick={onWard}>
                {wardPending ? <Spinner data-icon="inline-start" /> : <LogIn data-icon="inline-start" />}
                {t("login.withWard")}
              </Button>
            ) : (
              <Button className={passButton} type="submit" disabled={pending}>
                {pending ? <Spinner data-icon="inline-start" /> : <LogIn data-icon="inline-start" />}
                {t("login.submit")}
              </Button>
            )}
            {modes
              .filter((m) => m !== mode)
              .map((m) => {
                const { icon: Icon, label } = ways[m];
                return (
                  <Button key={m} variant="outline" className={passOther} type="button" disabled={pending || wardPending} onClick={() => { form.reset(); setPicked(m); }}>
                    <Icon data-icon="inline-start" />
                    {t(label)}
                  </Button>
                );
              })}
          </FieldGroup>
        )}
      </form>
    </PassPage>
  );
}
