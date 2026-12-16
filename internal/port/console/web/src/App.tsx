import { type ReactNode, useCallback, useContext, useEffect, useMemo, useState } from "react";

import { api, ApiError, config as loadConfig, type ConsoleConfig, type Me, setToken } from "./lib/api";
import { type Lang, LangContext, initialLang, useT } from "./lib/lang";
import { go, useRoute } from "./lib/router";
import { forgetToken, saveToken, savedToken, type Session, SessionContext, tokenFromFragment, useSession } from "./lib/session";
import { Login } from "./pages/Login";
import { pages, type PageDef } from "./pages";
import { Button, ErrorNote } from "./ui/kit";

type State =
  | { kind: "loading" }
  | { kind: "failed"; error: Error }
  | { kind: "signed-out"; config: ConsoleConfig; error?: string }
  | { kind: "signed-in"; config: ConsoleConfig; me?: Me };

export function App() {
  const [lang, setLangState] = useState<Lang>(initialLang);
  const setLang = useCallback((l: Lang) => {
    localStorage.setItem("weir.lang", l);
    setLangState(l);
  }, []);
  useEffect(() => {
    document.documentElement.lang = lang === "zh" ? "zh-CN" : "en";
  }, [lang]);
  return (
    <LangContext.Provider value={{ lang, setLang }}>
      <Root />
    </LangContext.Provider>
  );
}

// signIn checks a token and returns who it belongs to. A personal
// console's control key has no member: reading the accounts proves it.
async function signIn(cfg: ConsoleConfig, token: string): Promise<Me | undefined> {
  setToken(token);
  if (cfg.mode === "personal") {
    await api.get("/personal/accounts");
    return undefined;
  }
  return api.get<Me>("/weir/v1/me");
}

function Root() {
  const t = useT();
  const [state, setState] = useState<State>({ kind: "loading" });

  const attempt = useCallback(async (cfg: ConsoleConfig, token: string, remember: boolean) => {
    try {
      const me = await signIn(cfg, token);
      saveToken(token, remember);
      setState({ kind: "signed-in", config: cfg, me });
    } catch (e) {
      setToken("");
      const auth = e instanceof ApiError && (e.status === 401 || e.status === 403);
      if (auth) forgetToken();
      setState({ kind: "signed-out", config: cfg, error: auth ? t("That key was not accepted.", "这个密钥无效。") : (e as Error).message });
    }
  }, [t]);

  useEffect(() => {
    loadConfig().then(
      (cfg) => {
        const fragment = tokenFromFragment();
        const token = fragment || savedToken();
        if (token) attempt(cfg, token, false);
        else setState({ kind: "signed-out", config: cfg });
      },
      (error: Error) => setState({ kind: "failed", error }),
    );
  }, [attempt]);

  if (state.kind === "loading") return null;
  if (state.kind === "failed")
    return (
      <div className="mx-auto mt-24 max-w-md px-4">
        <ErrorNote error={state.error} />
      </div>
    );
  if (state.kind === "signed-out")
    return <Login config={state.config} error={state.error} onSubmit={(token, remember) => attempt(state.config, token, remember)} />;

  const session: Session = {
    config: state.config,
    me: state.me,
    admin: state.config.mode === "personal" || state.me?.member.role === "admin",
    signOut: () => {
      forgetToken();
      setToken("");
      go("");
      setState({ kind: "signed-out", config: state.config });
    },
  };
  return (
    <SessionContext.Provider value={session}>
      <Shell />
    </SessionContext.Provider>
  );
}

function Shell() {
  const t = useT();
  const session = useSession();
  const route = useRoute();
  const [menu, setMenu] = useState(false);
  const visible = useMemo(() => pages(t, session), [t, session]);
  const page: PageDef | undefined = visible.find((p) => p.path === route.split("/")[0]) ?? visible[0];
  useEffect(() => setMenu(false), [route]);
  useEffect(() => {
    document.title = page ? `${page.label} · weir` : "weir";
  }, [page]);

  return (
    <div className="min-h-screen lg:grid lg:grid-cols-[232px_1fr]">
      <header className="sticky top-0 z-10 flex h-14 items-center justify-between border-b border-line bg-background/90 px-4 backdrop-blur lg:hidden">
        <Brand />
        <Button tone="ghost" small onClick={() => setMenu((m) => !m)} aria-expanded={menu}>
          {t("Menu", "菜单")}
        </Button>
      </header>
      <aside className={`${menu ? "block" : "hidden"} border-b border-line bg-surface lg:sticky lg:top-0 lg:block lg:h-screen lg:border-r lg:border-b-0`}>
        <Sidebar pages={visible} current={page?.path} />
      </aside>
      <div className="min-w-0">
        <main className="mx-auto max-w-6xl px-4 py-6 sm:px-8 sm:py-8">{page ? page.render(route) : null}</main>
      </div>
    </div>
  );
}

function Brand() {
  const { config } = useSession();
  const t = useT();
  return (
    <a href="#/" className="flex items-center gap-2.5">
      <WeirMark />
      <span className="text-label-16">weir</span>
      <span className="rounded-full bg-neutral-200 px-2 text-label-12 text-muted">{config.mode === "personal" ? t("personal", "个人") : t("team", "团队")}</span>
    </a>
  );
}

function WeirMark() {
  return (
    <svg viewBox="0 0 32 32" className="size-7" aria-hidden="true">
      <rect width="32" height="32" rx="8" className="fill-accent" />
      <path d="M6 12h20M6 12c3 0 3 8 6 8s3-8 6-8 3 8 6 8" className="stroke-on-accent" strokeWidth="2.5" fill="none" strokeLinecap="round" />
    </svg>
  );
}

function Sidebar({ pages, current }: { pages: PageDef[]; current?: string }) {
  const t = useT();
  const session = useSession();
  const groups = [...new Set(pages.map((p) => p.group))];
  return (
    <nav className="flex h-full flex-col gap-5 overflow-y-auto px-3 py-4">
      <div className="hidden px-2 lg:block">
        <Brand />
      </div>
      {groups.map((g) => (
        <div key={g} className="flex flex-col gap-0.5">
          {g && <p className="px-2 pb-1 text-label-12 text-muted">{g}</p>}
          {pages
            .filter((p) => p.group === g)
            .map((p) => (
              <a
                key={p.path}
                href={`#/${p.path}`}
                aria-current={p.path === current ? "page" : undefined}
                className="rounded-sm px-2 py-1.5 text-label-14 text-muted transition-colors outline-focus hover:bg-neutral-200 hover:text-ink focus-visible:outline-2 aria-[current=page]:bg-accent-200 aria-[current=page]:text-accent-ink"
              >
                {p.label}
              </a>
            ))}
        </div>
      ))}
      <div className="mt-auto flex flex-col gap-2 border-t border-line px-2 pt-4">
        {session.me && (
          <p className="truncate text-label-12 text-muted">
            {session.me.member.name}
            {session.me.key ? ` · ${session.me.key.name || session.me.key.id}` : ""}
          </p>
        )}
        <Preferences />
        <Button tone="ghost" small className="justify-start" onClick={session.signOut}>
          {t("Sign out", "退出")}
        </Button>
        <p className="text-label-12 text-muted">weir {session.config.version}</p>
      </div>
    </nav>
  );
}

function Preferences() {
  const { lang, setLang } = useContext(LangContext);
  const [scheme, setScheme] = useState(() => localStorage.getItem("weir.scheme") ?? "system");
  useEffect(() => {
    const el = document.documentElement;
    el.classList.remove("light", "dark");
    if (scheme !== "system") el.classList.add(scheme);
    localStorage.setItem("weir.scheme", scheme);
  }, [scheme]);
  const pill = (active: boolean): string =>
    `h-6 rounded-[5px] px-2 text-label-12 ${active ? "bg-surface text-ink shadow-base" : "text-muted hover:text-ink"}`;
  const group = (children: ReactNode) => <div className="inline-flex gap-0.5 rounded-sm bg-neutral-200 p-0.5">{children}</div>;
  return (
    <div className="flex flex-wrap gap-2">
      {group(
        (["en", "zh"] as const).map((l) => (
          <button key={l} className={pill(lang === l)} onClick={() => setLang(l)}>
            {l === "en" ? "EN" : "中"}
          </button>
        )),
      )}
      {group(
        (["system", "light", "dark"] as const).map((s) => (
          <button key={s} className={pill(scheme === s)} onClick={() => setScheme(s)} aria-label={s}>
            {s === "system" ? "◐" : s === "light" ? "☀" : "☾"}
          </button>
        )),
      )}
    </div>
  );
}
