import "@/zod";
import { defineModule, SessionGate, useHost } from "@luminyra/console/embed";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { type AnyRouter, RouterProvider } from "@tanstack/react-router";
import type { ReactNode } from "react";

import { isAdmin, SessionContext, useSession } from "@/context/session";
import { Home } from "@/features/embed/home";
import { texts } from "@/i18n";
import { connect, settled, whoami } from "@/lib/api";
import { qk } from "@/lib/query-keys";
import type { Host } from "@/lib/ward";
import { product, queryClient } from "@/own";
import { makeRouter } from "@/router";

// The console as a part of another page, bridge's. App (app.tsx) is its
// counterpart where the console stands alone: here the page signed the
// operator in, at ward and in no other way, and weir is only asked who that
// is.

let ward: Host["ward"];

function Session({ children }: { children: ReactNode }) {
  const host = useHost()!;
  const queryClient = useQueryClient();
  const who = useQuery({ queryKey: qk.me("host"), queryFn: whoami, staleTime: Infinity });
  return (
    <SessionGate query={who}>
      {(me) => <SessionContext value={{ config: settled(), me, admin: isAdmin(me), update: (who) => queryClient.setQueryData(qk.me("host"), who), ward, atWard: true, signOut: host.signOut }}>{children}</SessionContext>}
    </SessionGate>
  );
}

function View({ router }: { router: AnyRouter }) {
  const session = useSession();
  const queryClient = useQueryClient();
  return <RouterProvider router={router} context={{ session, queryClient }} />;
}

export default defineModule({
  product,
  texts,
  connect: (to) => {
    ward = to.ward;
    connect(to);
  },
  client: queryClient,
  router: makeRouter,
  Session,
  View,
  Home,
});
