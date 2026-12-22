import { useQuery } from "@tanstack/react-query";
import { type LinkProps, useNavigate } from "@tanstack/react-router";
import { Command } from "cmdk";
import { cn } from "cn";
import { Boxes, Clock, CornerDownLeft, KeyRound, Languages, LogOut, type LucideIcon, Monitor, Moon, Plus, Route as RouteIcon, Search, Server, Sun, Tags, UserRound, Palette } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";

import { nav } from "@/components/layout/nav";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { Kbd } from "@/components/ui/kbd";
import { useSession } from "@/context/session";
import { type Theme, useTheme } from "@/context/theme-provider";
import { type Language, languages } from "@/i18n";
import { accents } from "@/lib/accent";
import { match } from "@/lib/finder";
import { appsQuery, keysQuery, membersQuery, modelsQuery, providersQuery, routesQuery } from "@/lib/queries";

type Kind = "page" | "provider" | "route" | "member" | "app" | "model" | "key";

// A Hit is a place the menu can open: what it is, where it goes, and the
// words beyond its title that find it.
interface Hit {
  id: string;
  kind: Kind;
  title: string;
  sub?: string;
  badge?: string;
  keywords?: string[];
  to: NonNullable<LinkProps["to"]>;
  params?: Record<string, string>;
  search?: Record<string, string>;
}

const icons: Record<Exclude<Kind, "page">, LucideIcon> = { provider: Server, route: RouteIcon, member: UserRound, app: Boxes, model: Tags, key: KeyRound };

// The places opened last are kept in the browser, newest first, and
// offered before anything is typed.
const recentKey = "weir.recent";
const recentMax = 5;

function readRecent(): Hit[] {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(recentKey) ?? "[]");
    return Array.isArray(v) ? (v as Hit[]).slice(0, recentMax) : [];
  } catch {
    return [];
  }
}

function remember(hit: Hit) {
  const rest = readRecent().filter((h) => h.id !== hit.id);
  localStorage.setItem(recentKey, JSON.stringify([hit, ...rest].slice(0, recentMax)));
}

// CommandMenu is the console's global search, opened from the header or
// with ⌘K / Ctrl K: pages, providers, routes, members, applications,
// models and keys, the places opened last, and the preferences, picked
// by the keyboard.
export default function CommandMenu({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t, i18n } = useTranslation();
  const { admin, signOut } = useSession();
  const { setTheme, setAccent } = useTheme();
  const navigate = useNavigate();
  const [query, setQuery] = useState("");
  const [recent, setRecent] = useState(readRecent);
  // The lists are read once something is typed, not as the menu opens:
  // the pages, actions and preferences need none of them.
  const typing = query.trim() !== "";
  const on = admin && open && typing;
  const providers = useQuery({ ...providersQuery, enabled: on });
  const routes = useQuery({ ...routesQuery, enabled: on });
  const members = useQuery({ ...membersQuery, enabled: on });
  const apps = useQuery({ ...appsQuery, enabled: on });
  const models = useQuery({ ...modelsQuery, enabled: on });
  const keys = useQuery({ ...keysQuery(), enabled: on });
  const memberName = (id: string) => members.data?.find((m) => m.id === id)?.name ?? "";
  const appName = (id: string) => apps.data?.find((a) => a.id === id)?.name ?? "";

  const close = (next: boolean) => {
    onOpenChange(next);
    if (!next) setQuery("");
    else setRecent(readRecent());
  };
  const go = (hit: Hit) => {
    if (hit.kind !== "page") remember(hit);
    close(false);
    void visit(hit);
  };
  // visit opens a hit's page; it goes by the hit's kind, since a recent
  // hit comes back from the browser's storage untyped.
  const visit = (hit: Hit) => {
    switch (hit.kind) {
      case "provider":
        return navigate({ to: "/providers/$name", params: { name: hit.params?.name ?? "" } });
      case "route":
        return navigate({ to: "/routes/$name", params: { name: hit.params?.name ?? "" } });
      case "model":
        return navigate({ to: "/models/$name", params: { name: hit.params?.name ?? "" } });
      case "app":
        return navigate({ to: "/applications/$id", params: { id: hit.params?.id ?? "" } });
      case "member":
      case "key":
        return navigate({ to: "/keys", search: { member: hit.search?.member } });
      case "page":
        return navigate({ to: hit.to });
    }
  };
  const run = (action: () => unknown) => {
    close(false);
    void action();
  };

  const pages = nav(admin).flatMap((g) => g.items);
  const groups: [string, Hit[]][] = [
    [t("nav.pages.providers"), (providers.data ?? []).map((p) => ({ id: `provider:${p.name}`, kind: "provider", title: p.name, sub: p.preset ? t("finder.preset", { name: p.preset }) : t("finder.custom"), badge: p.disabled ? t("common.off") : undefined, keywords: [p.preset ?? ""], to: "/providers/$name", params: { name: p.name } }))],
    [t("nav.pages.routes"), (routes.data ?? []).map((r) => ({ id: `route:${r.name}`, kind: "route", title: r.name, sub: r.description || t("finder.targets", { count: r.targets.length }), keywords: r.targets.map((x) => x.model ?? x.route ?? ""), to: "/routes/$name", params: { name: r.name } }))],
    [t("nav.pages.members"), (members.data ?? []).map((m) => ({ id: `member:${m.id}`, kind: "member", title: m.name, sub: m.email || (m.role === "admin" ? t("finder.admin") : t("finder.member")), badge: m.disabled ? t("common.off") : undefined, keywords: [m.email ?? ""], to: "/keys", search: { member: m.id } }))],
    [t("finder.applications"), (apps.data ?? []).map((a) => ({ id: `app:${a.id}`, kind: "app", title: a.name, sub: t("finder.application"), badge: a.disabled ? t("common.off") : undefined, to: "/applications/$id", params: { id: a.id } }))],
    [t("finder.models"), (models.data ?? []).map((m) => ({ id: `model:${m.name}`, kind: "model", title: m.name, sub: m.context_window ? t("finder.context", { count: Math.round(m.context_window / 1000) }) : t("finder.model"), to: "/models/$name", params: { name: m.name } }))],
    [t("nav.pages.keys"), (keys.data ?? []).filter((k) => !k.revoked_at).map((k) => ({ id: `key:${k.id}`, kind: "key", title: k.name || k.id, sub: [memberName(k.member_id), appName(k.application_id)].filter(Boolean).join(" · "), keywords: [k.id], to: "/keys", search: { member: k.member_id } }))],
  ];
  const loading = on && [providers, routes, members, apps, models, keys].some((q) => q.isPending);
  const schemes: [Theme, string, LucideIcon][] = [
    ["light", t("nav.light"), Sun],
    ["dark", t("nav.dark"), Moon],
    ["system", t("nav.system"), Monitor],
  ];

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent showCloseButton={false} className="top-[12vh] max-w-[calc(100%-2rem)] translate-y-0 gap-0 overflow-hidden rounded-2xl! p-0 shadow-2xl ring-border sm:max-w-2xl">
        <DialogTitle className="sr-only">{t("finder.title")}</DialogTitle>
        <DialogDescription className="sr-only">{t("finder.description")}</DialogDescription>
        <Command loop filter={match} className="flex flex-col" label={t("finder.title")}>
          <div className="flex h-14 items-center gap-3 border-b px-5">
            <Search className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
            <Command.Input value={query} onValueChange={setQuery} placeholder={admin ? t("finder.placeholder") : t("finder.placeholderMember")} className="h-full flex-1 bg-transparent text-base outline-none placeholder:text-muted-foreground" />
            <Kbd className="shrink-0">Esc</Kbd>
          </div>
          <Command.List className="max-h-[min(28rem,60vh)] scroll-py-2 overflow-y-auto overscroll-contain p-2 **:[[cmdk-group-heading]]:px-3 **:[[cmdk-group-heading]]:pt-3 **:[[cmdk-group-heading]]:pb-1.5 **:[[cmdk-group-heading]]:text-xs **:[[cmdk-group-heading]]:font-medium **:[[cmdk-group-heading]]:text-muted-foreground">
            {loading && typing ? <Command.Loading className="px-3 py-2 text-xs text-muted-foreground">{t("common.loading")}</Command.Loading> : null}
            <Command.Empty className="flex flex-col items-center gap-2 py-12 text-sm text-muted-foreground">
              <Search className="size-6 opacity-40" aria-hidden="true" />
              {t("finder.empty", { query: query.trim() })}
            </Command.Empty>

            {!typing && recent.length > 0 && (
              <Command.Group heading={t("finder.recent")}>
                {recent.map((h) => (
                  <Row key={`recent:${h.id}`} value={`recent ${h.id}`} keywords={[h.title]} icon={Clock} title={h.title} sub={h.sub} onSelect={() => go(h)} />
                ))}
              </Command.Group>
            )}

            {admin && (
              <Command.Group heading={t("finder.actions")}>
                <Row value="action add provider" keywords={[t("providers.add"), "provider", "add", t("providers.proxy")]} icon={Plus} title={t("providers.add")} onSelect={() => run(() => navigate({ to: "/providers", search: { create: 1 } }))} />
                <Row value="action create key" keywords={[t("keys.create"), "key", "create"]} icon={KeyRound} title={t("keys.create")} onSelect={() => run(() => navigate({ to: "/keys", search: { create: 1 } }))} />
              </Command.Group>
            )}

            <Command.Group heading={t("finder.pages")}>
              {pages.map((item) => (
                <Row key={item.to} value={`page ${item.to}`} keywords={[t(`nav.pages.${item.label}`), item.label]} icon={item.icon} title={t(`nav.pages.${item.label}`)} onSelect={() => go({ id: `page:${item.to}`, kind: "page", title: "", to: item.to })} />
              ))}
            </Command.Group>

            {typing &&
              groups.map(
                ([heading, hits]) =>
                  hits.length > 0 && (
                    <Command.Group key={heading} heading={heading}>
                      {hits.map((h) => (
                        <Row key={h.id} value={h.id} keywords={[h.title, h.sub ?? "", ...(h.keywords ?? [])]} icon={icons[h.kind as Exclude<Kind, "page">]} title={h.title} sub={h.sub} badge={h.badge} onSelect={() => go(h)} />
                      ))}
                    </Command.Group>
                  ),
              )}

            <Command.Group heading={t("finder.preferences")}>
              {schemes.map(([value, label, Icon]) => (
                <Row key={value} value={`scheme ${value}`} keywords={[label, t("nav.appearance")]} icon={Icon} title={t("finder.scheme", { name: label })} onSelect={() => run(() => setTheme(value))} />
              ))}
              {accents
                .filter((a) => a !== "custom")
                .map((a) => (
                  <Row key={a} value={`accent ${a}`} keywords={[t(`accent.names.${a}`), t("accent.label")]} icon={Palette} title={t("accent.use", { name: t(`accent.names.${a}`) })} onSelect={() => run(() => setAccent(a))} />
                ))}
              {(Object.keys(languages) as Language[])
                .filter((lng) => lng !== i18n.resolvedLanguage)
                .map((lng) => (
                  <Row key={lng} value={`language ${lng}`} keywords={[languages[lng], t("nav.language")]} icon={Languages} title={t("finder.language", { name: languages[lng] })} onSelect={() => run(() => i18n.changeLanguage(lng))} />
                ))}
              <Row value="sign out" keywords={[t("nav.signOut")]} icon={LogOut} title={t("nav.signOut")} tone="destructive" onSelect={() => run(signOut)} />
            </Command.Group>
          </Command.List>
          <div className="flex items-center gap-4 border-t bg-muted/40 px-5 py-2.5 text-xs text-muted-foreground">
            <Hint keys={["↑", "↓"]}>{t("finder.move")}</Hint>
            <Hint keys={[<CornerDownLeft key="enter" className="size-3" />]}>{t("finder.openHint")}</Hint>
            <Hint keys={["Esc"]}>{t("finder.close")}</Hint>
            {!typing && admin && <span className="ml-auto max-sm:hidden">{t("finder.tip")}</span>}
          </div>
        </Command>
      </DialogContent>
    </Dialog>
  );
}

// Row is one result: an icon in a tile, its title and a line under it, a
// badge, and the Enter key on the picked row.
function Row({ value, keywords, icon: Icon, title, sub, badge, tone, onSelect }: { value: string; keywords?: string[]; icon: LucideIcon; title: string; sub?: string; badge?: string; tone?: "destructive"; onSelect: () => void }) {
  return (
    <Command.Item
      value={value}
      keywords={keywords?.filter(Boolean)}
      onSelect={onSelect}
      className={cn("group flex cursor-pointer items-center gap-3 rounded-xl px-3 py-2 text-sm outline-none select-none data-[selected=true]:bg-brand-wash", tone === "destructive" && "text-destructive")}
    >
      <span className={cn("grid size-8 shrink-0 place-items-center rounded-lg border bg-card text-muted-foreground group-data-[selected=true]:border-transparent group-data-[selected=true]:text-brand-ink", tone === "destructive" && "text-destructive group-data-[selected=true]:text-destructive")} aria-hidden="true">
        <Icon className="size-4" />
      </span>
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate font-medium">{title}</span>
        {sub && <span className="truncate text-xs text-muted-foreground">{sub}</span>}
      </span>
      {badge && <span className="shrink-0 rounded-full bg-destructive/10 px-2 py-0.5 text-xs font-medium text-destructive">{badge}</span>}
      <CornerDownLeft className="size-4 shrink-0 text-muted-foreground opacity-0 group-data-[selected=true]:opacity-100" aria-hidden="true" />
    </Command.Item>
  );
}

function Hint({ keys, children }: { keys: ReactNode[]; children: ReactNode }) {
  return (
    <span className="flex items-center gap-1.5">
      {keys.map((k, i) => (
        <Kbd key={i} className="min-w-5 justify-center">
          {k}
        </Kbd>
      ))}
      {children}
    </span>
  );
}
