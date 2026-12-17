import { Link, useMatchRoute } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { nav } from "@/components/layout/nav";
import { NavUser } from "@/components/layout/nav-user";
import { Logo } from "@/components/logo";
import { Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupLabel, SidebarHeader, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarRail, useSidebar } from "@/components/ui/sidebar";
import { useSession } from "@/context/session";

// Brand is weir's mark and name, linking home.
export function Brand() {
  const { t } = useTranslation();
  return (
    <Link to="/" className="flex items-center gap-2.5 rounded-md outline-ring focus-visible:outline-2">
      <Logo className="size-8 shrink-0" />
      <span className="flex flex-col leading-none group-data-[collapsible=icon]:hidden">
        <span className="text-label-16">weir</span>
        <span className="mt-0.5 text-[11px] text-muted-foreground">{t("nav.tagline")}</span>
      </span>
    </Link>
  );
}

export function AppSidebar() {
  const { t } = useTranslation();
  const { admin } = useSession();
  const { setOpenMobile } = useSidebar();
  const matchRoute = useMatchRoute();
  return (
    <Sidebar collapsible="icon">
      <SidebarHeader className="p-3">
        <Brand />
      </SidebarHeader>
      <SidebarContent>
        {nav(admin).map((group, i) => (
          <SidebarGroup key={group.title ?? i}>
            {group.title && <SidebarGroupLabel>{t(`nav.groups.${group.title}`)}</SidebarGroupLabel>}
            <SidebarMenu>
              {group.items.map((item) => (
                <SidebarMenuItem key={item.to}>
                  <SidebarMenuButton isActive={!!matchRoute({ to: item.to, fuzzy: item.to !== "/" })} tooltip={t(`nav.pages.${item.label}`)} render={<Link to={item.to} onClick={() => setOpenMobile(false)} />}>
                    <item.icon />
                    <span>{t(`nav.pages.${item.label}`)}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              ))}
            </SidebarMenu>
          </SidebarGroup>
        ))}
      </SidebarContent>
      <SidebarFooter>
        <NavUser />
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  );
}
