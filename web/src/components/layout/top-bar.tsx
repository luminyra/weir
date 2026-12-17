import { Link, useLocation, useNavigate, useSearch } from "@tanstack/react-router";
import { ChevronLeft, Search } from "lucide-react";
import { Fragment, lazy, Suspense, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

import { Brand } from "@/components/layout/app-sidebar";
import { nav } from "@/components/layout/nav";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Button } from "@/components/ui/button";
import { Kbd } from "@/components/ui/kbd";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useSession } from "@/context/session";
import { fromOf, presetOf, presets, type Range } from "@/lib/range";

// The command menu is its own chunk, loaded the first time it opens.
const CommandMenu = lazy(() => import("@/components/layout/command-menu"));

// TopBar is the header of every signed-in page: where you are, the range
// of the pages that chart usage, and a search that jumps anywhere.
export function TopBar() {
  return (
    <header className="sticky top-0 z-30 flex h-14 shrink-0 items-center gap-2 border-b bg-background/90 px-3 backdrop-blur-sm sm:px-4">
      <SidebarTrigger />
      <div className="md:hidden">
        <Brand compact />
      </div>
      <Crumbs />
      <div className="ml-auto flex items-center gap-2">
        <RangeSelect />
        <Finder />
      </div>
    </header>
  );
}

// Crumbs names the page's group, the page and, on a detail page, the
// item, each but the last a link.
function Crumbs() {
  const { t } = useTranslation();
  const { admin } = useSession();
  const pathname = useLocation({ select: (l) => l.pathname });
  const groups = nav(admin);
  const group = groups.find((g) => g.items.some((i) => (i.to === "/" ? pathname === "/" : pathname === i.to || pathname.startsWith(`${i.to}/`))));
  const item = group?.items.find((i) => (i.to === "/" ? pathname === "/" : pathname === i.to || pathname.startsWith(`${i.to}/`)));
  if (!item) return null;
  const detail = pathname.length > item.to.length + 1 ? decodeURIComponent(pathname.slice(item.to.length + 1)) : "";
  const page = t(`nav.pages.${item.label}`);
  return (
    <>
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
    </>
  );
}

// The pages whose range the top bar sets.
const ranged = new Set(["/", "/usage", "/me"]);

// RangeSelect picks the last 7, 30 or 90 days of the page's charts. A
// custom range, picked on the usage page, leaves none pressed.
function RangeSelect() {
  const { t } = useTranslation();
  const pathname = useLocation({ select: (l) => l.pathname });
  const search: Range = useSearch({ strict: false });
  const navigate = useNavigate();
  if (!ranged.has(pathname)) return null;
  const current = presetOf(search);
  return (
    <ToggleGroup
      variant="outline"
      size="sm"
      spacing={0}
      aria-label={t("range.label")}
      value={current ? [String(current)] : []}
      onValueChange={(v) => {
        const days = Number(v[0]);
        if (days) void navigate({ to: ".", search: (prev: Range) => ({ ...prev, from: fromOf(days), to: undefined }), replace: true });
      }}
    >
      {presets.map((n) => (
        <ToggleGroupItem key={n} value={String(n)} aria-label={t("range.last", { count: n })} className="px-2.5 tabular-nums">
          {t("range.short", { count: n })}
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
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
      <Button variant="outline" size="sm" className="gap-2 text-muted-foreground max-sm:size-8 max-sm:px-0 sm:w-40 sm:justify-start lg:w-56" onClick={() => show(true)} aria-label={t("finder.open")}>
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
