import { Crumbs } from "@luminyra/console/crumbs";
import { useQuery } from "@tanstack/react-query";
import { useLocation } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { nav } from "@/components/layout/nav";
import { useSession } from "@/context/session";
import { appsQuery } from "@/lib/queries";

// PageCrumbs names the page's group, the page and, on a detail page, the
// item.
export function PageCrumbs() {
  const { t } = useTranslation();
  const { admin } = useSession();
  const pathname = useLocation({ select: (l) => l.pathname });
  const apps = useQuery({ ...appsQuery, enabled: admin && pathname.startsWith("/applications/") });
  const within = (to: string) => (to === "/" ? pathname === "/" : pathname === to || pathname.startsWith(`${to}/`));
  const group = nav(admin).find((g) => g.items.some((i) => within(i.to)));
  const item = group?.items.find((i) => within(i.to));
  if (!item) return null;
  const raw = pathname.length > item.to.length + 1 ? decodeURIComponent(pathname.slice(item.to.length + 1)) : "";
  // An application's page is named by its ID; the crumb shows its name.
  const detail = item.to === "/applications" ? (apps.data?.find((a) => a.id === raw)?.name ?? raw) : raw;
  // A page outside any group, with no item open, is named by its title alone.
  if (!group?.title && !detail) return null;
  const page = { label: t(`nav.pages.${item.label}`), to: item.to };
  return <Crumbs items={[...(group?.title ? [{ label: t(`nav.groups.${group.title}`), wide: true }] : []), page, ...(detail ? [{ label: detail }] : [])]} back={detail ? page : undefined} />;
}
