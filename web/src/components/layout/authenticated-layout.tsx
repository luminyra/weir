import { Outlet, useLocation } from "@tanstack/react-router";
import { motion } from "motion/react";

import { AppSidebar, Brand } from "@/components/layout/app-sidebar";
import { SidebarInset, SidebarProvider, SidebarTrigger } from "@/components/ui/sidebar";

// The sidebar remembers whether it is open in a cookie, as shadcn's does.
function sidebarOpen(): boolean {
  return !document.cookie.split("; ").includes("sidebar_state=false");
}

// AuthenticatedLayout is the shell of a signed-in console: the sidebar,
// a header with its trigger, and the page, which comes in with a short
// rise as the route changes.
export function AuthenticatedLayout() {
  const pathname = useLocation({ select: (l) => l.pathname });
  return (
    <SidebarProvider defaultOpen={sidebarOpen()}>
      <AppSidebar />
      <SidebarInset className="min-w-0">
        <header className="sticky top-0 z-30 flex h-14 items-center gap-3 border-b bg-background/85 px-3 backdrop-blur md:border-none md:bg-transparent md:backdrop-blur-none">
          <SidebarTrigger />
          <div className="md:hidden">
            <Brand />
          </div>
        </header>
        <motion.main key={pathname} initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.2 }} className="mx-auto w-full max-w-6xl px-4 pt-5 pb-10 sm:px-8 md:pt-0">
          <Outlet />
        </motion.main>
      </SidebarInset>
    </SidebarProvider>
  );
}
