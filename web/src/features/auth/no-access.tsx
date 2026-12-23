import { entryButton, EntryPage } from "@luminyra/console/entry-page";
import { Button } from "@luminyra/console/ui/button";
import { LogOut } from "lucide-react";
import { useTranslation } from "react-i18next";

// NoAccess is what someone signed in at ward sees when weir turns them
// away: their member is disabled, or ward gives them none of the roles
// weir asks for.
export function NoAccess({ message, onSignOut }: { message: string; onSignOut: () => void }) {
  const { t } = useTranslation();
  return (
    <EntryPage title={t("noAccess.title")} hint={t("noAccess.description")} detail={message} pitch={t("login.pitch")}>
      <Button className={entryButton} onClick={onSignOut}>
        <LogOut data-icon="inline-start" />
        {t("noAccess.signOut")}
      </Button>
    </EntryPage>
  );
}
