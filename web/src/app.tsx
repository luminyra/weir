import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { lazy, Suspense, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { ErrorAlert } from "@/components/error-alert";
import { Skeleton } from "@/components/ui/skeleton";
import { forgetToken, saveToken, savedToken, type Session, SessionContext } from "@/context/session";
import type { Credentials } from "@/features/auth/login";
import { api, cookieSession, ApiError, config as loadConfig, me as signIn, setToken as setApiToken } from "@/lib/api";
import { router } from "@/router";

// The sign-in page is its own chunk, with the form library it needs; a
// remembered token never loads it.
const Login = lazy(() => import("@/features/auth/login").then((m) => ({ default: m.Login })));

function rejected(e: Error): boolean {
  return e instanceof ApiError && (e.status === 401 || e.status === 403);
}

// App reads config.json, checks the token kept from an earlier visit, and
// shows the console to whoever it belongs to, or the sign-in page.
export function App() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const config = useQuery({ queryKey: ["config"], queryFn: loadConfig, staleTime: Infinity, retry: false });
  const [token, setToken] = useState(savedToken);
  const me = useQuery({
    queryKey: ["me", token],
    queryFn: () =>
      signIn(token).catch((e: Error) => {
        if (rejected(e)) forgetToken();
        throw e;
      }),
    enabled: config.isSuccess && token !== "",
    staleTime: Infinity,
    retry: false,
  });
  const login = useMutation({
    gcTime: 0,
    mutationFn: async ({ token, name, password, remember }: Credentials) => {
      if (!token) {
        setApiToken("");
        await api.post("/weir/v1/auth/login", { name, password, remember });
      }
      return signIn(token || cookieSession);
    },
    meta: { inline: true },
    onSuccess: (who, { token: key, remember }) => {
      const token = key || cookieSession;
      forgetToken();
      saveToken(token, remember);
      queryClient.setQueryData(["me", token], who);
      setToken(token);
      login.reset();
    },
  });

  if (config.isPending) return <Booting />;
  if (config.isError) return <ErrorAlert error={config.error} className="mx-auto mt-24 max-w-md" />;
  const failure = login.error ?? (token ? me.error : null);
  if (token === "" || me.isError) {
    return (
      <Suspense fallback={null}>
        <Login passwordAvailable={new URL(config.data.server).origin === window.location.origin && window.isSecureContext} pending={login.isPending} error={failure ? (rejected(failure) ? t("login.rejected") : failure instanceof ApiError && failure.status === 429 ? t("login.throttled") : failure.message) : undefined} onSubmit={(c) => login.mutate(c)} />
      </Suspense>
    );
  }
  if (me.isPending) return <Booting />;

  const session: Session = {
    config: config.data,
    me: me.data,
    admin: me.data.member.role === "admin" && (!me.data.key || !!me.data.key.admin),
    signOut: async () => {
      if (token === cookieSession) {
        try {
          await api.post("/weir/v1/auth/logout");
        } catch {
          toast.error(t("login.logoutError"));
          return;
        }
      }
      forgetToken();
      setApiToken("");
      void router.navigate({ to: "/" });
      queryClient.removeQueries({ predicate: (q) => q.queryKey[0] !== "config" });
      login.reset();
      setToken("");
    },
  };
  return (
    <SessionContext value={session}>
      <RouterProvider router={router} context={{ session, queryClient }} />
    </SessionContext>
  );
}

// Booting stands in for the shell while the configuration and a saved
// token are checked.
function Booting() {
  const { t } = useTranslation();
  return (
    <div className="min-h-svh md:grid md:grid-cols-[16rem_1fr]" role="status" aria-label={t("common.loading")}>
      <div className="hidden flex-col gap-3 border-r bg-sidebar px-4 py-5 md:flex">
        <Skeleton className="mb-3 h-7 w-24" />
        {Array.from({ length: 8 }, (_, i) => (
          <Skeleton key={i} className="h-5 w-36" />
        ))}
      </div>
      <div className="mx-auto w-full max-w-6xl px-4 py-16 sm:px-8">
        <Skeleton className="h-7 w-48" />
        <Skeleton className="mt-2 h-4 w-80 max-w-full" />
        <div className="mt-6 grid grid-cols-2 gap-3 lg:grid-cols-4">
          {Array.from({ length: 4 }, (_, i) => (
            <Skeleton key={i} className="h-24" />
          ))}
        </div>
        <Skeleton className="mt-4 h-56" />
      </div>
    </div>
  );
}
