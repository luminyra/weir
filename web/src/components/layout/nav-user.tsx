import { Link } from "@tanstack/react-router";
import { ChevronDown, Languages, LogOut, Monitor, Moon, Sun, UserRound } from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import { useTranslation } from "react-i18next";

import { AccentPicker } from "@/components/accent-picker";
import { MemberAvatar } from "@/components/member-avatar";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Button } from "@/components/ui/button";
import { useSession } from "@/context/session";
import { type Theme, useTheme } from "@/context/theme-provider";
import { type Language, languages } from "@/i18n";

// SchemeToggle flips between light and dark from the header, as
// TailAdmin's does; the user menu still offers following the system.
export function SchemeToggle() {
  const { t } = useTranslation();
  const { theme, setTheme } = useTheme();
  const dark = theme === "dark" || (theme === "system" && matchMedia("(prefers-color-scheme: dark)").matches);
  return (
    <Button
      variant="ghost"
      size="icon"
      className="relative overflow-hidden rounded-full text-muted-foreground max-md:text-sidebar-foreground max-md:hover:bg-white/10 max-md:[&_svg]:text-sidebar-foreground"
      aria-label={dark ? t("nav.light") : t("nav.dark")}
      onClick={(e) => {
        const box = e.currentTarget.getBoundingClientRect();
        setTheme(dark ? "light" : "dark", { x: box.left + box.width / 2, y: box.top + box.height / 2 });
      }}
    >
      <AnimatePresence initial={false} mode="wait">
        <motion.span
          key={dark ? "sun" : "moon"}
          className="grid place-items-center"
          initial={{ rotate: -90, scale: 0.4, opacity: 0 }}
          animate={{ rotate: 0, scale: 1, opacity: 1 }}
          exit={{ rotate: 90, scale: 0.4, opacity: 0 }}
          transition={{ duration: 0.35, ease: [0.4, 0, 0.2, 1] }}
        >
          {dark ? <Sun /> : <Moon />}
        </motion.span>
      </AnimatePresence>
    </Button>
  );
}

// NavUser is the header's user menu: who is signed in, the language, the
// color scheme and signing out.
export function NavUser() {
  const { t, i18n } = useTranslation();
  const { me, config, signOut } = useSession();
  const { theme, setTheme } = useTheme();
  const host = new URL(config.server).host;
  const who = (
    <>
      <MemberAvatar name={me.member.name} src={me.member.avatar} />
      <span className="hidden max-w-40 text-left text-sm leading-tight sm:grid">
        <span className="truncate font-medium">{me.member.name}</span>
        <span className="truncate text-xs font-normal text-muted-foreground">{me.key ? me.key.name || me.key.id : host}</span>
      </span>
    </>
  );
  const schemes: [Theme, string, typeof Sun][] = [
    ["system", t("nav.system"), Monitor],
    ["light", t("nav.light"), Sun],
    ["dark", t("nav.dark"), Moon],
  ];
  return (
        <DropdownMenu>
          <DropdownMenuTrigger className="flex items-center gap-3 rounded-full py-0.5 pr-1 pl-0.5 text-foreground outline-ring hover:opacity-90 max-md:text-sidebar-foreground max-md:outline-sidebar-ring focus-visible:outline-2">
            {who}
            <ChevronDown className="size-4 text-muted-foreground max-md:text-sidebar-foreground" />
          </DropdownMenuTrigger>
          <DropdownMenuContent className="min-w-60 rounded-2xl p-3" side="bottom" align="end" sideOffset={14}>
            <DropdownMenuGroup>
              <DropdownMenuLabel className="flex items-center gap-3 font-normal">
                <MemberAvatar name={me.member.name} src={me.member.avatar} />
                <span className="flex min-w-0 flex-col">
                  <span className="truncate font-medium text-foreground">{me.member.name}</span>
                  <span className="truncate text-xs">{me.member.email || host}</span>
                </span>
              </DropdownMenuLabel>
              <DropdownMenuItem render={<Link to="/me" hash="profile" />}>
                <UserRound />
                {t("profile.edit")}
              </DropdownMenuItem>
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              <DropdownMenuLabel>{t("nav.language")}</DropdownMenuLabel>
              <DropdownMenuRadioGroup value={i18n.resolvedLanguage} onValueChange={(lng: Language) => i18n.changeLanguage(lng)}>
                {(Object.keys(languages) as Language[]).map((lng) => (
                  <DropdownMenuRadioItem key={lng} value={lng} closeOnClick={false}>
                    <Languages />
                    {languages[lng]}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              <DropdownMenuLabel>{t("nav.appearance")}</DropdownMenuLabel>
              <DropdownMenuRadioGroup value={theme} onValueChange={(v: Theme, d) => { const e = d.event as MouseEvent | undefined; setTheme(v, e && e.clientX ? { x: e.clientX, y: e.clientY } : undefined); }}>
                {schemes.map(([value, label, Icon]) => (
                  <DropdownMenuRadioItem key={value} value={value} closeOnClick={false}>
                    <Icon />
                    {label}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              <DropdownMenuLabel>{t("accent.label")}</DropdownMenuLabel>
              <AccentPicker size="sm" className="max-w-56 px-2 pt-1 pb-2" />
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuItem variant="destructive" onClick={signOut}>
              <LogOut />
              {t("nav.signOut")}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
  );
}
