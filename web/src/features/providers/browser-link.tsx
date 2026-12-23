import { zodResolver } from "@hookform/resolvers/zod";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { Spinner } from "@luminyra/console/ui/spinner";
import { useMutation } from "@tanstack/react-query";
import { ExternalLink, Link2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { api } from "@/lib/api";
import { required } from "@/lib/schemas";

const linkSchema = z.object({ label: required, callback: required });

// BrowserLink links a billing account to a provider. Weir
// makes a sign-in link, and the admin pastes back the loopback URL the
// browser lands on after signing in.
export function BrowserLink({ path, claude }: { path: string; claude: boolean }) {
  const [profile, setProfile] = useState("");
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(linkSchema), defaultValues: { label: "", callback: "" } });
  const start = useMutation({
    // Making a link changes no list.
    meta: { inline: true, invalidates: false },
    mutationFn: async () => {
      // The window opens now, while the click still allows it, and goes
      // to the sign-in page once weir has made the link.
      const popup = window.open("about:blank", "_blank");
      if (popup) popup.opener = null;
      try {
        const r = await api.post<{ authorization_url: string }>(`${path}/oauth/start`, claude ? { profile: profile.trim() } : {});
        popup?.location.replace(r.authorization_url);
        return r.authorization_url;
      } catch (e) {
        popup?.close();
        throw e;
      }
    },
  });
  return (
    <FormDialog
      form={form}
      trigger={
        <Button size="sm">
          <Link2 data-icon="inline-start" />
          {claude ? t("providers.linkClaude") : t("providers.linkChatGPT")}
        </Button>
      }
      open={open}
      onOpenChange={(next) => {
        if (next) {
          setProfile("");
          form.reset({ label: "", callback: "" });
          start.reset();
        }
        setOpen(next);
      }}
      title={claude ? t("providers.linkClaude") : t("providers.linkChatGPT")}
      submitLabel={t("providers.completeAuthorization")}
      done={t("common.done")}
      onSubmit={(v) => api.post(`${path}/oauth/complete`, v)}
    >
      <div className="flex flex-wrap items-center gap-3">
        {claude && <label className="grid w-full gap-2 text-sm">
          Claude User Profile ID
          <Input placeholder="uprof_…" value={profile} disabled={start.isPending} onChange={e => { setProfile(e.target.value); start.reset(); form.setValue("callback", ""); }} />
        </label>}
        <Button type="button" variant="outline" disabled={start.isPending || (claude && !profile.trim().startsWith("uprof_"))} onClick={() => { form.setValue("callback", ""); start.mutate(); }}>
          {start.isPending && <Spinner />}
          {start.data ? t("providers.newLink") : t("providers.makeLink")}
        </Button>
        {start.data && (
          <a className="inline-flex items-center gap-1 text-sm text-link hover:underline" href={start.data} target="_blank" rel="noreferrer">
            {t("providers.openAuthorization")}
            <ExternalLink className="size-3.5" />
          </a>
        )}
      </div>
      <ErrorAlert error={start.error} />
      <FormField control={form.control} name="label" label={t("providers.accountLabel")}>
        {(field) => <Input {...field} />}
      </FormField>
      <FormField control={form.control} name="callback" label={t("providers.callbackURL")} description={claude ? t("providers.claudeCallback") : t("providers.callbackHint")}>
        {(field) => <Input {...field} autoComplete="off" spellCheck={false} placeholder="http://localhost:…/callback?code=…" className="font-mono text-[13px]" />}
      </FormField>
    </FormDialog>
  );
}
