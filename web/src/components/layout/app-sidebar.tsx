import { Sidebar } from "@luminyra/console/sidebar";
import { useMatchRoute } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { nav } from "@/components/layout/nav";
import { useSession } from "@/context/session";

export function AppSidebar() {
  const { t } = useTranslation();
  const { admin } = useSession();
  const matchRoute = useMatchRoute();
  const groups = nav(admin).map((group) => ({
    title: group.title && t(`nav.groups.${group.title}`),
    items: group.items.map((item) => ({ to: item.to, label: t(`nav.pages.${item.label}`), icon: item.icon, active: !!matchRoute({ to: item.to, fuzzy: item.to !== "/" }) })),
  }));
  return <Sidebar tagline={t("nav.tagline")} groups={groups} />;
}
