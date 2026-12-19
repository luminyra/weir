import { Link, useMatchRoute } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { nav } from "@/components/layout/nav";
import { Logo } from "@/components/logo";
import { Sidebar, SidebarContent, SidebarGroup, SidebarGroupLabel, SidebarHeader, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarRail, useSidebar } from "@/components/ui/sidebar";
import { useSession } from "@/context/session";

// Brand is weir's mark and name, linking home; compact drops the line
// under the name.
export function Brand({ compact }: { compact?: boolean }) {
  const { t } = useTranslation();
  return (
    <Link to="/" className="flex items-center gap-2.5 rounded-md outline-ring focus-visible:outline-2">
      <Logo className={compact ? "size-7 shrink-0" : "size-8 shrink-0"} />
      <span className="flex flex-col leading-none group-data-[collapsible=icon]:hidden">
        <span className="text-[17px] font-semibold tracking-tight">weir</span>
        {!compact && <span className="mt-1 text-xs text-muted-foreground">{t("nav.tagline")}</span>}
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
      <SidebarHeader className="h-[4.5rem] justify-center px-6 group-data-[collapsible=icon]:items-center group-data-[collapsible=icon]:px-2">
        <Brand />
      </SidebarHeader>
      <SidebarContent>
        {nav(admin).map((group, i) => (
          <SidebarGroup key={group.title ?? i} className="px-4 py-1 group-data-[collapsible=icon]:items-center group-data-[collapsible=icon]:px-2">
            {group.title && <SidebarGroupLabel className="mb-1 text-xs font-medium tracking-wider text-muted-foreground/80 uppercase">{t(`nav.groups.${group.title}`)}</SidebarGroupLabel>}
            <SidebarMenu className="gap-1">
              {group.items.map((item) => (
                <SidebarMenuItem key={item.to}>
                  <SidebarMenuButton
                    isActive={!!matchRoute({ to: item.to, fuzzy: item.to !== "/" })}
                    tooltip={t(`nav.pages.${item.label}`)}
                    className="h-10 gap-3 rounded-lg px-3 font-medium text-foreground/80 group-data-[collapsible=icon]:size-10! group-data-[collapsible=icon]:justify-center hover:bg-muted hover:text-foreground data-active:bg-brand-wash data-active:font-medium data-active:text-brand-ink data-active:hover:bg-brand-wash [&_svg]:size-5! [&_svg]:text-muted-foreground hover:[&_svg]:text-foreground data-active:[&_svg]:text-brand-ink"
                    render={<Link to={item.to} onClick={() => setOpenMobile(false)} />}
                  >
                    <item.icon />
                    <span>{t(`nav.pages.${item.label}`)}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              ))}
            </SidebarMenu>
          </SidebarGroup>
        ))}
      </SidebarContent>
            <SidebarRail />
    </Sidebar>
  );
}
