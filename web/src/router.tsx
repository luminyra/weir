import type { RouterPlace } from "@luminyra/console/embed";
import { record, scrolls, withRecords } from "@luminyra/console/records";
import { NotFound } from "@luminyra/console/not-found";
import type { QueryClient } from "@tanstack/react-query";
import { type AnyRouter, createRootRouteWithContext, createRoute, createRouter, lazyRouteComponent, redirect } from "@tanstack/react-router";
import { z } from "zod";

import { AuthenticatedLayout } from "@/components/layout/authenticated-layout";
import type { Session } from "@/context/session";

interface RouterContext {
  session: Session;
  queryClient: QueryClient;
}

// Routes live in the URL's hash, so any static host serves one file for
// every page and a reload never reaches the API's paths. Each page is its
// own chunk, loaded when the page is first opened.

const rootRoute = createRootRouteWithContext<RouterContext>()({
  component: AuthenticatedLayout,
  notFoundComponent: NotFound,
});

// Everything but the account page is for admin keys; any other key lands
// on its own account.
const adminRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "admin",
  beforeLoad: ({ context }) => {
    if (!context.session.admin) throw redirect({ to: "/me", replace: true });
  },
});

// The sign-in page's address, for whoever is signed in by now.
const signInRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/sign-in",
  beforeLoad: () => {
    throw redirect({ to: "/", replace: true });
  },
});

const day = z.string().regex(/^\d{4}-\d{2}-\d{2}$/);

// A page's range lives in the URL; the top bar sets it.
const rangeSearch = z.object({ from: day.optional().catch(undefined), to: day.optional().catch(undefined) });

const overviewRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/",
  validateSearch: rangeSearch,
  component: lazyRouteComponent(() => import("@/features/overview"), "Overview"),
});

// A usage page's range and grouping live in the URL.
const usageSearch = rangeSearch.extend({
  by: z.string().optional().catch(undefined),
  member: z.string().optional().catch(undefined),
  application: z.string().optional().catch(undefined),
  project: z.string().optional().catch(undefined),
});

const usageRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/usage",
  validateSearch: usageSearch.extend({ view: z.enum(["trends", "requests"]).optional().catch(undefined) }),
  component: lazyRouteComponent(() => import("@/features/usage"), "Usage"),
});

const providersRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/providers",
  validateSearch: z.object({ create: z.literal(1).optional().catch(undefined) }),
  component: withRecords(lazyRouteComponent(() => import("@/features/providers"), "Providers")),
});

const providerRoute = createRoute({
  getParentRoute: () => providersRoute,
  path: "$name",
  validateSearch: z.object({ test: z.literal(1).optional().catch(undefined) }),
  ...record(lazyRouteComponent(() => import("@/features/providers/provider-detail"), "ProviderDetail")),
});

const proxiesRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/proxies",
  component: lazyRouteComponent(() => import("@/features/proxies"), "Proxies"),
});

const accountsRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/accounts",
  component: lazyRouteComponent(() => import("@/features/accounts"), "Accounts"),
});

const routesRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/routes",
  component: withRecords(lazyRouteComponent(() => import("@/features/routes"), "Routes")),
});

const routeRoute = createRoute({
  getParentRoute: () => routesRoute,
  path: "$name",
  ...record(lazyRouteComponent(() => import("@/features/routes/route-detail"), "RouteDetail")),
});

const modelsRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/models",
  validateSearch: z.object({ tab: z.enum(["known", "yours"]).optional().catch(undefined) }),
  component: withRecords(lazyRouteComponent(() => import("@/features/models"), "Models")),
});

const membersRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/members",
  component: lazyRouteComponent(() => import("@/features/members"), "Members"),
});

const keysRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/keys",
  validateSearch: z.object({ member: z.string().optional().catch(undefined), create: z.literal(1).optional().catch(undefined) }),
  component: lazyRouteComponent(() => import("@/features/keys"), "Keys"),
});

const applicationsRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/applications",
  component: withRecords(lazyRouteComponent(() => import("@/features/applications"), "Applications")),
});

const applicationRoute = createRoute({
  getParentRoute: () => applicationsRoute,
  path: "$id",
  ...record(lazyRouteComponent(() => import("@/features/applications/app-detail"), "AppDetail")),
});

const modelRoute = createRoute({
  getParentRoute: () => modelsRoute,
  path: "$name",
  ...record(lazyRouteComponent(() => import("@/features/models/model-detail"), "ModelDetail")),
});

const budgetsRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/budgets",
  component: lazyRouteComponent(() => import("@/features/budgets"), "Budgets"),
});

const capacityRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/capacity",
  component: lazyRouteComponent(() => import("@/features/capacity"), "Capacity"),
});

const alertsRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/alerts",
  component: lazyRouteComponent(() => import("@/features/alerts"), "Alerts"),
});

const safetyRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/safety",
  component: lazyRouteComponent(() => import("@/features/safety"), "Safety"),
});

const mcpRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/mcp",
  component: lazyRouteComponent(() => import("@/features/mcp"), "MCP"),
});

// The audit log's filters live in the URL. A name of digits alone reads as a
// number there.
const word = z.coerce.string().optional().catch(undefined);

const auditRoute = createRoute({
  getParentRoute: () => adminRoute,
  path: "/audit",
  validateSearch: rangeSearch.extend({ actor: word, action: word, resource: word }),
  component: lazyRouteComponent(() => import("@/features/audit"), "Audit"),
});

const meRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/me",
  validateSearch: usageSearch,
  component: lazyRouteComponent(() => import("@/features/me"), "Me"),
});

const routeTree = rootRoute.addChildren([
  signInRoute,
  adminRoute.addChildren([overviewRoute, usageRoute, providersRoute.addChildren([providerRoute]), accountsRoute, proxiesRoute, routesRoute.addChildren([routeRoute]), modelsRoute.addChildren([modelRoute]), membersRoute, keysRoute, applicationsRoute.addChildren([applicationRoute]), budgetsRoute, capacityRoute, safetyRoute, mcpRoute, alertsRoute, auditRoute]),
  meRoute,
]);

// makeRouter makes the router of these pages, for a history and the part of the
// address before them.
export const makeRouter = (at: RouterPlace) => {
  const router = createRouter({
    routeTree,
    ...at,
    // Whoever renders the router passes the session and query client.
    context: { session: undefined!, queryClient: undefined! },
    defaultPreload: "intent",
    scrollRestoration: scrolls((): AnyRouter => router),
  });
  return router;
};

export type Router = ReturnType<typeof makeRouter>;

declare module "@tanstack/react-router" {
  interface Register {
    router: Router;
  }
}
