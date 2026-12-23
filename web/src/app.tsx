import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { ErrorAlert } from "@/components/error-alert";
import { NoAccess } from "@/features/auth/no-access";
import { Skeleton } from "@/components/ui/skeleton";
import { forgetToken, saveToken, savedToken, type Session, SessionContext } from "@/context/session";
import type { Credentials } from "@/features/auth/login";
import { api, cookieSession, ApiError, config as loadConfig, me as signIn, setToken as setApiToken, signInMethods, wardSession } from "@/lib/api";
import { outlivesSession } from "@/lib/cache";
import { qk } from "@/lib/query-keys";
import { callback, finish, signIn as signInAtWard, signOutURL } from "@/lib/ward";
import { router } from "@/router";

// The sign-in page is its own chunk, with the form library it needs; a
// remembered token never loads it.
const Login = lazy(() => import("@/features/auth/login").then((m) => ({ default: m.Login })));

// expire ends a session the server no longer accepts; App sets it while
// someone is signed in.
let expire: (() => void) | null = null;

// expireSession signs out locally after a request was refused with 401:
// the token is forgotten and the sign-in page shows. It does nothing
// while no one is signed in, so a failed sign-in is left to its form.
export function expireSession() {
  const end = expire;
  expire = null;
  end?.();
}

function rejected(e: Error): boolean {
  return e instanceof ApiError && (e.status === 401 || e.status === 403);
}

const wanted = () => /^#\/sign-in\b/.test(window.location.hash);

// The query ward sent the browser back with, read once as the page loads.
const returned = callback();

// App reads config.json, finishes a sign-in at ward, checks the token kept
// from an earlier visit, and shows the console to whoever it belongs to.
// Where weir signs members in at ward, whoever is not signed in goes to
// ward's login page at once. The console's own sign-in page shows without
// ward, after a sign-in there failed, and at #/sign-in, the way in with a
// password or a key.
export function App() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const config = useQuery({ queryKey: qk.config(), queryFn: loadConfig, staleTime: Infinity, retry: false });
  const methods = useQuery({ queryKey: qk.signIn(), queryFn: signInMethods, enabled: config.isSuccess, staleTime: Infinity });
  const [token, setToken] = useState(() => (returned ? "" : savedToken()));
  const back = useQuery({
    queryKey: qk.wardCallback(),
    queryFn: async () => {
      forgetToken();
      await finish(returned!);
      saveToken(wardSession, false);
      return true;
    },
    enabled: !!returned,
    staleTime: Infinity,
    gcTime: Infinity,
    retry: false,
  });
  useEffect(() => {
    if (back.data) setToken(wardSession);
  }, [back.data]);
  const me = useQuery({
    queryKey: qk.me(token),
    queryFn: () =>
      signIn(token).catch((e: Error) => {
        // Someone ward knows but weir turns away stays signed in at ward
        // until they sign out there.
        if (rejected(e) && token !== wardSession) forgetToken();
        throw e;
      }),
    enabled: config.isSuccess && token !== "",
    staleTime: Infinity,
    retry: false,
  });
  const login = useMutation({
    // Under "me", so a 401 while signing in is the form's to show.
    mutationKey: ["me", "sign-in"],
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
      queryClient.setQueryData(qk.me(token), who);
      setToken(token);
      login.reset();
    },
  });

  const wardLogin = useMutation({ mutationKey: ["me", "ward"], gcTime: 0, meta: { inline: true }, mutationFn: () => signInAtWard(methods.data!.ward!) });

  // halted keeps the console from going to ward by itself.
  const [halted, setHalted] = useState(wanted);
  useEffect(() => {
    const onHash = () => wanted() && setHalted(true);
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);
  // A ward session kept from before that weir refuses now has run out.
  const ranOut = token === wardSession && !back.data && me.error instanceof ApiError && me.error.status === 401;
  const failure = login.error ?? wardLogin.error ?? (ranOut ? null : token ? me.error : back.error);
  const leaving = !!methods.data?.ward && !halted && !failure && !back.isLoading && (ranOut || (token === "" && savedToken() === ""));
  const gone = useRef(false);
  const { mutate: leave } = wardLogin;
  useEffect(() => {
    if (!leaving || gone.current) return;
    gone.current = true;
    leave();
  }, [leaving, leave]);

  const signedIn = token !== "" && me.isSuccess;
  useEffect(() => {
    if (!signedIn) return;
    expire = () => {
      // Only a session from ward is renewed there, unless it ends right
      // after ward gave it, as the next one would.
      const stay = token !== wardSession || (!!returned && performance.now() < 60_000);
      if (stay) setHalted(true);
      forgetToken();
      setApiToken("");
      void router.navigate({ to: "/" });
      queryClient.removeQueries({ predicate: (q) => !outlivesSession(q.queryKey) });
      setToken("");
      if (stay) toast.error(t("login.expired"));
    };
    return () => {
      expire = null;
    };
  }, [signedIn, token, queryClient, t]);

  const signOut = async () => {
    let elsewhere: string | null = null;
    if (token === cookieSession) {
      try {
        await api.post("/weir/v1/auth/logout");
      } catch {
        toast.error(t("login.logoutError"));
        return;
      }
    } else if (token === wardSession) {
      // Signing out goes through ward, or its sign-on would let the
      // browser straight back in.
      elsewhere = await signOutURL();
    }
    forgetToken();
    setApiToken("");
    if (elsewhere) {
      window.location.assign(elsewhere);
      return;
    }
    setHalted(true);
    void router.navigate({ to: "/" });
    queryClient.removeQueries({ predicate: (q) => !outlivesSession(q.queryKey) });
    login.reset();
    setToken("");
  };

  if (config.isPending || back.isLoading || (token === "" && savedToken() === wardSession)) return <Booting />;
  if (config.isError) return <ErrorAlert error={config.error} className="mx-auto mt-24 max-w-md" />;
  if (token === wardSession && me.error instanceof ApiError && me.error.status === 403) return <NoAccess message={me.error.message} onSignOut={() => void signOut()} />;
  if (leaving || (token === "" && methods.isPending)) return <div className="min-h-svh bg-sidebar" role="status" aria-label={t("common.loading")} />;
  const failed = (e: Error) => (rejected(e) ? t("login.rejected") : e instanceof ApiError && e.status === 429 ? t("login.throttled") : e === back.error ? t("login.wardFailed", { reason: e.message }) : e.message);
  if (token === "" || me.isError) {
    return (
      <Suspense fallback={null}>
        <Login
          ward={!!methods.data?.ward}
          loading={methods.isPending}
          passwordAvailable={methods.data?.password !== false && new URL(config.data.server).origin === window.location.origin && window.isSecureContext}
          pending={login.isPending}
          wardPending={wardLogin.isPending}
          error={failure ? failed(failure) : undefined}
          onSubmit={(c) => login.mutate(c)}
          onWard={() => wardLogin.mutate()}
        />
      </Suspense>
    );
  }
  if (me.isPending) return <Booting />;

  const session: Session = {
    config: config.data,
    me: me.data,
    admin: me.data.member.role === "admin" && (!me.data.key || !!me.data.key.admin),
    update: (who) => queryClient.setQueryData(qk.me(token), who),
    ward: methods.data?.ward ?? null,
    atWard: token === wardSession,
    signOut: () => void signOut(),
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
    <div className="grid min-h-svh bg-sidebar max-md:grid-rows-[4rem_1fr] md:grid-cols-[18rem_1fr]" role="status" aria-label={t("common.loading")}>
      <div className="hidden flex-col gap-4 px-7 py-5 md:flex">
        <Skeleton className="mb-4 h-7 w-24 bg-on-field/15" />
        {Array.from({ length: 8 }, (_, i) => (
          <Skeleton key={i} className="h-5 w-36 bg-on-field/15" />
        ))}
      </div>
      <div className="bg-background max-md:row-start-2 md:torn">
        <div className="mx-auto w-full max-w-[82rem] p-4 sm:p-6 lg:px-12 lg:pt-20">
        <Skeleton className="h-64 rounded-3xl bg-ticket" />
        <div className="mt-6 grid grid-cols-2 gap-3 lg:grid-cols-4">
          {Array.from({ length: 4 }, (_, i) => (
            <Skeleton key={i} className="h-24" />
          ))}
        </div>
        <Skeleton className="mt-4 h-56" />
        </div>
      </div>
    </div>
  );
}
