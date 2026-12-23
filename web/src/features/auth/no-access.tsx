import { LogOut } from "lucide-react";
import { useTranslation } from "react-i18next";

import { passButton, passHint, PassPage } from "@/components/pass-page";
import { Button } from "@/components/ui/button";

// NoAccess is what someone signed in at ward sees when weir turns them
// away: their member is disabled, or ward gives them none of the roles
// weir asks for.
export function NoAccess({ message, onSignOut }: { message: string; onSignOut: () => void }) {
  const { t } = useTranslation();
  return (
    <PassPage title={t("noAccess.title")}>
      <div>
        <h1 className="text-title md:text-[2.75rem] md:leading-tight">{t("noAccess.title")}</h1>
        <p className={`mt-3 ${passHint}`}>{t("noAccess.description")}</p>
        <p className={`mt-3 text-sm ${passHint}`}>{message}</p>
      </div>
      <Button className={passButton} onClick={onSignOut}>
        <LogOut data-icon="inline-start" />
        {t("noAccess.signOut")}
      </Button>
    </PassPage>
  );
}
