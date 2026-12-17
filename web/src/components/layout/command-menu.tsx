import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Languages, LogOut, Monitor, Moon, Route as RouteIcon, Server, Sun } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { nav } from "@/components/layout/nav";
import { Command, CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList, CommandSeparator } from "@/components/ui/command";
import { useSession } from "@/context/session";
import { type Theme, useTheme } from "@/context/theme-provider";
import { type Language, languages } from "@/i18n";
import { providersQuery, routesQuery } from "@/lib/queries";

// CommandMenu jumps to any page, provider or route, and switches the
// language and the scheme, from the keyboard.
export default function CommandMenu({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t, i18n } = useTranslation();
  const { admin, signOut } = useSession();
  const { setTheme } = useTheme();
  const navigate = useNavigate();
  const providers = useQuery({ ...providersQuery, enabled: admin && open });
  const routes = useQuery({ ...routesQuery, enabled: admin && open });
  const run = (action: () => unknown) => {
    onOpenChange(false);
    void action();
  };
  const schemes: [Theme, string, ReactNode][] = [
    ["light", t("nav.light"), <Sun key="light" />],
    ["dark", t("nav.dark"), <Moon key="dark" />],
    ["system", t("nav.system"), <Monitor key="system" />],
  ];
  return (
    <CommandDialog open={open} onOpenChange={onOpenChange} title={t("finder.title")} description={t("finder.description")}>
      <Command>
        <CommandInput placeholder={t("finder.placeholder")} />
        <CommandList>
          <CommandEmpty>{t("finder.empty")}</CommandEmpty>
          <CommandGroup heading={t("finder.pages")}>
            {nav(admin).flatMap((g) =>
              g.items.map((item) => (
                <CommandItem key={item.to} value={`page ${t(`nav.pages.${item.label}`)} ${item.label}`} onSelect={() => run(() => navigate({ to: item.to }))}>
                  <item.icon />
                  {t(`nav.pages.${item.label}`)}
                </CommandItem>
              )),
            )}
          </CommandGroup>
          {(providers.data?.length ?? 0) > 0 && (
            <CommandGroup heading={t("nav.pages.providers")}>
              {providers.data?.map((p) => (
                <CommandItem key={p.id} value={`provider ${p.name}`} onSelect={() => run(() => navigate({ to: "/providers/$name", params: { name: p.name } }))}>
                  <Server />
                  {p.name}
                  {p.disabled && <span className="ml-auto text-xs text-destructive">{t("common.off")}</span>}
                </CommandItem>
              ))}
            </CommandGroup>
          )}
          {(routes.data?.length ?? 0) > 0 && (
            <CommandGroup heading={t("nav.pages.routes")}>
              {routes.data?.map((r) => (
                <CommandItem key={r.id} value={`route ${r.name}`} onSelect={() => run(() => navigate({ to: "/routes/$name", params: { name: r.name } }))}>
                  <RouteIcon />
                  {r.name}
                </CommandItem>
              ))}
            </CommandGroup>
          )}
          <CommandSeparator />
          <CommandGroup heading={t("finder.preferences")}>
            {schemes.map(([value, label, icon]) => (
              <CommandItem key={value} value={`scheme ${label}`} onSelect={() => run(() => setTheme(value))}>
                {icon}
                {t("finder.scheme", { name: label })}
              </CommandItem>
            ))}
            {(Object.keys(languages) as Language[])
              .filter((lng) => lng !== i18n.resolvedLanguage)
              .map((lng) => (
                <CommandItem key={lng} value={`language ${languages[lng]}`} onSelect={() => run(() => i18n.changeLanguage(lng))}>
                  <Languages />
                  {t("finder.language", { name: languages[lng] })}
                </CommandItem>
              ))}
            <CommandItem value={`sign out ${t("nav.signOut")}`} onSelect={() => run(signOut)}>
              <LogOut />
              {t("nav.signOut")}
            </CommandItem>
          </CommandGroup>
        </CommandList>
      </Command>
    </CommandDialog>
  );
}
