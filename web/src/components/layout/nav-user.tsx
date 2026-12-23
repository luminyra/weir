import { DropdownMenuItem } from "@luminyra/console/ui/dropdown-menu";
import { UserMenu } from "@luminyra/console/user-menu";
import { Link } from "@tanstack/react-router";
import { UserRound } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";

// NavUser is the header's user menu: who is signed in, to which weir or
// with which key, and their own profile.
export function NavUser() {
  const { t } = useTranslation();
  const { me, config, signOut } = useSession();
  const host = new URL(config.server).host;
  return (
    <UserMenu who={{ name: me.member.name, avatar: me.member.avatar, line: me.key ? me.key.name || me.key.id : host, details: [me.member.email || host] }} onSignOut={signOut}>
      <DropdownMenuItem render={<Link to="/me" hash="profile" />}>
        <UserRound />
        {t("profile.edit")}
      </DropdownMenuItem>
    </UserMenu>
  );
}
