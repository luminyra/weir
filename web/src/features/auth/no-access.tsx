import { LogOut, ShieldX } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Logo } from "@/components/logo";
import { Button } from "@/components/ui/button";

// NoAccess is what someone signed in at ward sees when weir turns them
// away: their member is disabled, or ward gives them none of the roles
// weir asks for.
export function NoAccess({ message, onSignOut }: { message: string; onSignOut: () => void }) {
  const { t } = useTranslation();
  return (
    <div className="flex min-h-svh items-center justify-center px-4">
      <title>{`${t("noAccess.title")} · weir`}</title>
      <div className="flex w-full max-w-md flex-col items-start gap-5">
        <Logo className="size-10" />
        <div className="flex items-start gap-3">
          <ShieldX className="mt-1 size-5 shrink-0 text-destructive" aria-hidden="true" />
          <div>
            <h1 className="text-title">{t("noAccess.title")}</h1>
            <p className="mt-2 text-sm text-muted-foreground">{t("noAccess.description")}</p>
            <p className="mt-2 text-xs text-muted-foreground">{message}</p>
          </div>
        </div>
        <Button onClick={onSignOut}>
          <LogOut data-icon="inline-start" />
          {t("noAccess.signOut")}
        </Button>
      </div>
    </div>
  );
}
