import { Link, useLocation, useNavigate, useSearch } from "@tanstack/react-router";
import { ChevronLeft, Search } from "lucide-react";
import { Fragment, lazy, Suspense, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { useQuery } from "@tanstack/react-query";

import { Brand } from "@/components/layout/app-sidebar";
import { appsQuery } from "@/lib/queries";
import { Segmented } from "@/components/segmented";
import { NavUser, SchemeToggle } from "@/components/layout/nav-user";
import { nav } from "@/components/layout/nav";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Button } from "@/components/ui/button";
import { Kbd } from "@/components/ui/kbd";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { useSession } from "@/context/session";
import { fromOf, presetOf, presets, type Range } from "@/lib/range";

// The command menu is its own chunk, loaded the first time it opens.
const CommandMenu = lazy(() => import("@/components/layout/command-menu"));

// TopBar is the header of every signed-in page: where you are, the range
// of the pages that chart usage, and a search that jumps anywhere.
export function TopBar() {
  return (
    <header className="sticky top-0 z-30 flex h-16 shrink-0 items-center gap-3 bg-background/95 px-3 backdrop-blur-sm max-md:bg-sidebar max-md:text-sidebar-foreground sm:px-6 lg:px-12">
      <SidebarTrigger variant="ghost" className="-ml-2 size-9 rounded-lg text-muted-foreground max-md:text-sidebar-foreground max-md:hover:bg-white/10 max-md:[&_svg]:text-sidebar-foreground" />
      <div className="md:hidden">
        <Brand compact />
      </div>
      <Finder />
      <div className="flex items-center gap-2 sm:ml-auto sm:gap-3">
        <SchemeToggle />
        <NavUser />
      </div>
    </header>
  );
}

// Crumbs names the page's group, the page and, on a detail page, the
// item, each but the last a link.
export function Crumbs() {
  const { t } = useTranslation();
  const { admin } = useSession();
  const pathname = useLocation({ select: (l) => l.pathname });
  const apps = useQuery({ ...appsQuery, enabled: admin && pathname.startsWith("/applications/") });
  const groups = nav(admin);
  const group = groups.find((g) => g.items.some((i) => (i.to === "/" ? pathname === "/" : pathname === i.to || pathname.startsWith(`${i.to}/`))));
  const item = group?.items.find((i) => (i.to === "/" ? pathname === "/" : pathname === i.to || pathname.startsWith(`${i.to}/`)));
  if (!item) return null;
  const raw = pathname.length > item.to.length + 1 ? decodeURIComponent(pathname.slice(item.to.length + 1)) : "";
  // An application's page is named by its ID; the crumb shows its name.
  const detail = item.to === "/applications" ? (apps.data?.find((a) => a.id === raw)?.name ?? raw) : raw;
  // A page outside any group, with no item open, is named by its title alone.
  if (!group?.title && !detail) return null;
  const page = t(`nav.pages.${item.label}`);
  return (
    <div className="mb-4 flex min-w-0 items-center">
      {detail && (
        <Link to={item.to} className="flex min-w-0 items-center gap-0.5 rounded-md text-sm text-muted-foreground outline-ring hover:text-foreground focus-visible:outline-2 md:hidden">
          <ChevronLeft className="size-4 shrink-0" aria-hidden="true" />
          <span className="truncate">{page}</span>
        </Link>
      )}
    <Breadcrumb aria-label={t("nav.breadcrumb")} className="hidden min-w-0 md:block">
      <BreadcrumbList className="flex-nowrap">
        {group?.title && (
          <Fragment>
            <BreadcrumbItem className="hidden lg:inline-flex">{t(`nav.groups.${group.title}`)}</BreadcrumbItem>
            <BreadcrumbSeparator className="hidden lg:block" />
          </Fragment>
        )}
        {detail ? (
          <>
            <BreadcrumbItem>
              <BreadcrumbLink render={<Link to={item.to} />}>{page}</BreadcrumbLink>
            </BreadcrumbItem>
            <BreadcrumbSeparator />
            <BreadcrumbItem className="min-w-0">
              <BreadcrumbPage className="truncate">{detail}</BreadcrumbPage>
            </BreadcrumbItem>
          </>
        ) : (
          <BreadcrumbItem>
            <BreadcrumbPage>{page}</BreadcrumbPage>
          </BreadcrumbItem>
        )}
      </BreadcrumbList>
    </Breadcrumb>
    </div>
  );
}

// The pages whose range the top bar sets.
const ranged = new Set(["/", "/usage", "/me"]);

// RangeSelect picks the last 7, 30 or 90 days of the page's charts. A
// custom range, picked on the usage page, leaves none pressed.
export function RangeSelect() {
  const { t } = useTranslation();
  const pathname = useLocation({ select: (l) => l.pathname });
  const search: Range = useSearch({ strict: false });
  const navigate = useNavigate();
  if (!ranged.has(pathname)) return null;
  const current = presetOf(search);
  return (
    <Segmented
      label={t("range.label")}
      value={current ? String(current) : undefined}
      onChange={(v) => {
        const days = Number(v);
        if (days) void navigate({ to: ".", search: (prev: Range) => ({ ...prev, from: fromOf(days), to: undefined }), replace: true });
      }}
      items={presets.map((n) => ({ value: String(n), label: t("range.short", { count: n }), ariaLabel: t("range.last", { count: n }) }))}
    />
  );
}

// Finder opens the command menu, from its button or with ⌘K / Ctrl+K.
function Finder() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const show = (next: boolean) => {
    if (next) setLoaded(true);
    setOpen(next);
  };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key.toLowerCase() === "k" && (e.metaKey || e.ctrlKey)) {
        e.preventDefault();
        setLoaded(true);
        setOpen((o) => !o);
      }
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);
  const mac = /Mac|iPhone|iPad/.test(navigator.platform);
  return (
    <>
      <Button variant="outline" className="h-9 gap-2.5 rounded-lg border-transparent bg-muted font-normal text-muted-foreground shadow-none max-md:text-sidebar-foreground max-md:hover:bg-white/10 max-md:[&_svg]:text-sidebar-foreground max-sm:ml-auto max-sm:size-9 max-sm:bg-transparent max-sm:px-0 max-sm:shadow-none sm:w-64 sm:justify-start xl:w-[26rem]" onClick={() => show(true)} aria-label={t("finder.open")}>
        <Search data-icon="inline-start" />
        <span className="hidden sm:inline">{t("finder.button")}</span>
        <Kbd className="ml-auto hidden lg:inline-flex">{mac ? "⌘K" : "Ctrl K"}</Kbd>
      </Button>
      {loaded && (
        <Suspense fallback={null}>
          <CommandMenu open={open} onOpenChange={show} />
        </Suspense>
      )}
    </>
  );
}
