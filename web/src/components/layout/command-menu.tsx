import { AppMark } from "@luminyra/console/app-mark";
import { CommandPalette, PaletteGroup, PaletteRow } from "@luminyra/console/command-palette";
import type { CommandMenuProps } from "@luminyra/console/shell";
import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Boxes, KeyRound, type LucideIcon, Plus, Route as RouteIcon, Server, Tags, UserRound } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";

import { nav } from "@/components/layout/nav";
import { useSession } from "@/context/session";
import { useAppMark } from "@/lib/app-mark";
import { appsQuery, keysQuery, membersQuery, modelsQuery, providersQuery, routesQuery } from "@/lib/queries";

// A Hit is a row of something of the gateway's: where it opens, and the
// words beyond its title that find it.
interface Hit {
  id: string;
  title: string;
  sub?: string;
  badge?: string;
  keywords?: string[];
  path: string;
  // mark stands there in place of the icon of its kind.
  mark?: ReactNode;
  search?: Record<string, string>;
}

// CommandMenu is the console's global search, opened from the header or
// with ⌘K / Ctrl K: pages, providers, routes, members, applications,
// models and keys, the places opened last, and the preferences, picked
// by the keyboard.
export default function CommandMenu({ open, onOpenChange }: CommandMenuProps) {
  const { t } = useTranslation();
  const { admin, signOut } = useSession();
  const navigate = useNavigate();
  const [query, setQuery] = useState("");
  // The lists are read once something is typed, not as the menu opens:
  // the pages, actions and preferences need none of them.
  const typing = query.trim() !== "";
  const on = admin && open && typing;
  const providers = useQuery({ ...providersQuery, enabled: on });
  const routes = useQuery({ ...routesQuery, enabled: on });
  const members = useQuery({ ...membersQuery, enabled: on });
  const apps = useQuery({ ...appsQuery, enabled: on });
  const { mark } = useAppMark(on);
  const models = useQuery({ ...modelsQuery, enabled: on });
  const keys = useQuery({ ...keysQuery(), enabled: on });
  const memberName = (id: string) => members.data?.find((m) => m.id === id)?.name ?? "";
  const appName = (id: string) => apps.data?.find((a) => a.id === id)?.name ?? "";

  const pages = nav(admin).flatMap((g) => g.items);
  const groups: [heading: string, icon: LucideIcon, hits: Hit[]][] = [
    [t("nav.pages.providers"), Server, (providers.data ?? []).map((p) => ({ id: `provider:${p.name}`, title: p.name, sub: p.preset ? t("finder.preset", { name: p.preset }) : t("finder.custom"), badge: p.disabled ? t("common.off") : undefined, keywords: [p.preset ?? ""], path: `/providers/${encodeURIComponent(p.name)}` }))],
    [t("nav.pages.routes"), RouteIcon, (routes.data ?? []).map((r) => ({ id: `route:${r.name}`, title: r.name, sub: r.description || t("finder.targets", { count: r.targets.length }), keywords: r.targets.map((x) => x.model ?? x.route ?? ""), path: `/routes/${encodeURIComponent(r.name)}` }))],
    [t("nav.pages.members"), UserRound, (members.data ?? []).map((m) => ({ id: `member:${m.id}`, title: m.name, sub: m.email || (m.role === "admin" ? t("finder.admin") : t("finder.member")), badge: m.disabled ? t("common.off") : undefined, keywords: [m.email ?? ""], path: "/keys", search: { member: m.id } }))],
    [t("finder.applications"), Boxes, (apps.data ?? []).map((a) => ({ id: `app:${a.id}`, title: a.name, sub: t("finder.application"), badge: a.disabled ? t("common.off") : undefined, path: `/applications/${encodeURIComponent(a.id)}`, mark: <AppMark {...mark(a)} size="sm" beside /> }))],
    [t("finder.models"), Tags, (models.data ?? []).map((m) => ({ id: `model:${m.name}`, title: m.name, sub: m.context_window ? t("finder.context", { count: Math.round(m.context_window / 1000) }) : t("finder.model"), path: `/models/${encodeURIComponent(m.name)}` }))],
    [t("nav.pages.keys"), KeyRound, (keys.data ?? []).filter((k) => !k.revoked_at).map((k) => ({ id: `key:${k.id}`, title: k.name || k.id, sub: [memberName(k.member_id), appName(k.application_id)].filter(Boolean).join(" · "), keywords: [k.id], path: "/keys", search: { member: k.member_id } }))],
  ];
  const loading = on && [providers, routes, members, apps, models, keys].some((q) => q.isPending);
  return (
    <CommandPalette open={open} onOpenChange={onOpenChange} query={query} onQueryChange={setQuery} placeholder={admin ? undefined : t("finder.placeholderMember")} tip={admin ? t("finder.tip") : undefined} loading={loading} onSignOut={signOut}>
      {admin && (
        <PaletteGroup heading={t("finder.actions")}>
          <PaletteRow value="action add provider" keywords={[t("providers.add"), "provider", "add", t("providers.proxy")]} icon={Plus} title={t("providers.add")} runs={() => navigate({ to: "/providers", search: { create: 1 } })} />
          <PaletteRow value="action create key" keywords={[t("keys.create"), "key", "create"]} icon={KeyRound} title={t("keys.create")} runs={() => navigate({ to: "/keys", search: { create: 1 } })} />
        </PaletteGroup>
      )}

      <PaletteGroup heading={t("finder.pages")}>
        {pages.map((item) => (
          <PaletteRow key={item.to} value={`page ${item.to}`} keywords={[t(`nav.pages.${item.label}`), item.label]} icon={item.icon} title={t(`nav.pages.${item.label}`)} opens={{ path: item.to }} />
        ))}
      </PaletteGroup>

      {typing &&
        groups.map(
          ([heading, icon, hits]) =>
            hits.length > 0 && (
              <PaletteGroup key={heading} heading={heading}>
                {hits.map((h) => (
                  <PaletteRow key={h.id} value={h.id} keywords={[h.title, h.sub ?? "", ...(h.keywords ?? [])]} icon={h.mark ? undefined : icon} mark={h.mark} title={h.title} sub={h.sub} badge={h.badge} opens={{ title: h.title, sub: h.sub, path: h.path, search: h.search }} />
                ))}
              </PaletteGroup>
            ),
        )}
    </CommandPalette>
  );
}
