import { CSPProvider } from "@base-ui/react/csp-provider";
import { Dialog } from "@base-ui/react/dialog";
import { Menu } from "@base-ui/react/menu";
import { Check, ChevronsUpDown, Languages, LogOut, Menu as MenuIcon, Monitor, Moon, Sun, X } from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import { type ReactNode, useCallback, useContext, useEffect, useMemo, useState } from "react";

import { api, ApiError, config as loadConfig, type ConsoleConfig, type Me, setToken } from "./lib/api";
import { type Lang, LangContext, initialLang, useT } from "./lib/lang";
import { go, useRoute } from "./lib/router";
import { forgetToken, saveToken, savedToken, type Session, SessionContext, useSession } from "./lib/session";
import { Login } from "./pages/Login";
import { pages, type PageDef } from "./pages";
import { ErrorNote, IconButton, Skeleton, TipProvider, Toaster, focus } from "./ui/kit";
import { backdrop, drawer, MotionProvider, popup } from "./ui/motion";

type State =
  | { kind: "loading" }
  | { kind: "failed"; error: Error }
  | { kind: "signed-out"; config: ConsoleConfig; error?: string }
  | { kind: "signed-in"; config: ConsoleConfig; me: Me };

export function App() {
  const [lang, setLangState] = useState<Lang>(initialLang);
  const setLang = useCallback((l: Lang) => {
    localStorage.setItem("weir.lang", l);
    setLangState(l);
  }, []);
  useEffect(() => {
    document.documentElement.lang = lang === "zh" ? "zh-CN" : "en";
  }, [lang]);
  // The console runs under a CSP without inline <style>; styles.css holds
  // the one rule Base UI would inject.
  return (
    <CSPProvider disableStyleElements>
      <MotionProvider>
        <LangContext.Provider value={{ lang, setLang }}>
          <TipProvider>
            <Toaster>
              <Root />
            </Toaster>
          </TipProvider>
        </LangContext.Provider>
      </MotionProvider>
    </CSPProvider>
  );
}

// signIn checks a token and returns who it belongs to.
async function signIn(token: string): Promise<Me> {
  setToken(token);
  return api.get<Me>("/weir/v1/me");
}

function Root() {
  const t = useT();
  const [state, setState] = useState<State>({ kind: "loading" });

  const attempt = useCallback(async (cfg: ConsoleConfig, token: string, remember: boolean) => {
    try {
      const me = await signIn(token);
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
        const token = savedToken();
        if (token) attempt(cfg, token, false);
        else setState({ kind: "signed-out", config: cfg });
      },
      (error: Error) => setState({ kind: "failed", error }),
    );
  }, [attempt]);

  if (state.kind === "loading") return <Booting />;
  if (state.kind === "failed")
    return (
      <div className="mx-auto mt-24 max-w-md px-4">
        <ErrorNote error={state.error} />
      </div>
    );
  if (state.kind === "signed-out")
    return <Login error={state.error} onSubmit={(token, remember) => attempt(state.config, token, remember)} />;

  const session: Session = {
    config: state.config,
    me: state.me,
    admin: state.me.member.role === "admin",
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

// Booting stands in for the shell while the configuration and a saved
// token are checked.
function Booting() {
  const t = useT();
  return (
    <div className="min-h-screen lg:grid lg:grid-cols-[240px_1fr]" role="status" aria-label={t("Loading", "加载中")}>
      <div className="hidden flex-col gap-3 border-r border-line bg-surface px-4 py-5 lg:flex">
        <Skeleton className="mb-3 h-7 w-24" />
        {Array.from({ length: 8 }, (_, i) => (
          <Skeleton key={i} className="h-5 w-36" />
        ))}
      </div>
      <div className="mx-auto w-full max-w-6xl px-4 py-8 sm:px-8">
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
    <div className="min-h-screen lg:grid lg:grid-cols-[240px_1fr]">
      <header className="sticky top-0 z-30 flex h-14 items-center justify-between border-b border-line bg-background/85 px-3 backdrop-blur lg:hidden">
        <Dialog.Root open={menu} onOpenChange={setMenu}>
          <Dialog.Trigger render={<IconButton icon={MenuIcon} label={t("Menu", "菜单")} />} />
          <AnimatePresence>
            {menu && (
          <Dialog.Portal keepMounted>
            <Dialog.Backdrop className="fixed inset-0 z-40 bg-black/40" render={backdrop} />
            <Dialog.Popup render={drawer} className="fixed inset-y-0 left-0 z-40 w-72 max-w-[85vw] bg-surface shadow-modal outline-none">
              <Dialog.Title className="sr-only">{t("Menu", "菜单")}</Dialog.Title>
              <Dialog.Close render={<IconButton icon={X} label={t("Close", "关闭")} className="absolute top-3 right-3" />} />
              <Sidebar pages={visible} current={page?.path} />
            </Dialog.Popup>
          </Dialog.Portal>
            )}
          </AnimatePresence>
        </Dialog.Root>
        <Brand />
        <span className="size-9" />
      </header>
      <aside className="hidden border-r border-line bg-surface lg:sticky lg:top-0 lg:block lg:h-screen">
        <Sidebar pages={visible} current={page?.path} />
      </aside>
      <div className="min-w-0">
        <motion.main key={route} initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.2 }} className="mx-auto max-w-6xl px-4 py-6 sm:px-8 sm:py-8">
          {page ? page.render(route) : null}
        </motion.main>
      </div>
    </div>
  );
}

function Brand() {
  return (
    <a href="#/" className={`${focus} flex items-center gap-2.5 rounded-sm`}>
      <WeirMark />
      <span className="text-label-16">weir</span>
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
  const groups = [...new Set(pages.map((p) => p.group))];
  return (
    <nav className="flex h-full flex-col gap-5 overflow-y-auto px-3 py-4">
      <div className="px-2">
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
                className={`${focus} flex items-center gap-2.5 rounded-sm px-2 py-1.5 text-label-14 text-muted transition-colors hover:bg-neutral-200 hover:text-ink aria-[current=page]:bg-accent-200 aria-[current=page]:text-accent-ink`}
              >
                <p.icon size={16} aria-hidden="true" className="shrink-0" />
                {p.label}
              </a>
            ))}
        </div>
      ))}
      <div className="mt-auto border-t border-line pt-3">
        <UserMenu />
      </div>
    </nav>
  );
}

const schemes = ["system", "light", "dark"] as const;
type Scheme = (typeof schemes)[number];

function useScheme(): [Scheme, (s: Scheme) => void] {
  const [scheme, setScheme] = useState<Scheme>(() => {
    const saved = localStorage.getItem("weir.scheme");
    return saved === "light" || saved === "dark" ? saved : "system";
  });
  useEffect(() => {
    const el = document.documentElement;
    el.classList.remove("light", "dark");
    if (scheme !== "system") el.classList.add(scheme);
    localStorage.setItem("weir.scheme", scheme);
  }, [scheme]);
  return [scheme, setScheme];
}

// UserMenu holds who is signed in, the language, the colour scheme and
// signing out.
function UserMenu() {
  const t = useT();
  const session = useSession();
  const { lang, setLang } = useContext(LangContext);
  const [scheme, setScheme] = useScheme();
  const { member, key } = session.me;
  const host = new URL(session.config.server).host;
  const item = "flex h-8 cursor-default items-center gap-2 rounded-[6px] px-2 text-copy-14 outline-none select-none data-highlighted:bg-neutral-200";
  const radio = (value: string, label: ReactNode, icon: ReactNode) => (
    <Menu.RadioItem value={value} className={`${item} justify-between`} closeOnClick={false}>
      <span className="flex items-center gap-2">
        {icon}
        {label}
      </span>
      <Menu.RadioItemIndicator className="text-accent-ink">
        <Check size={14} aria-hidden="true" />
      </Menu.RadioItemIndicator>
    </Menu.RadioItem>
  );
  const heading = "px-2 pt-1.5 pb-1 text-label-12 text-muted";
  const [open, setOpen] = useState(false);
  return (
    <Menu.Root open={open} onOpenChange={setOpen}>
      <Menu.Trigger className={`${focus} flex w-full cursor-pointer items-center gap-2.5 rounded-sm px-2 py-1.5 text-left transition-colors hover:bg-neutral-200 data-popup-open:bg-neutral-200`}>
        <span className="flex size-8 shrink-0 items-center justify-center rounded-full bg-accent-200 text-label-14 text-accent-ink uppercase">{member.name.slice(0, 1)}</span>
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-label-14">{member.name}</span>
          <span className="truncate text-label-12 text-muted">{key ? key.name || key.id : host}</span>
        </span>
        <ChevronsUpDown size={14} className="shrink-0 text-muted" aria-hidden="true" />
      </Menu.Trigger>
      <AnimatePresence>
        {open && (
      <Menu.Portal keepMounted>
        <Menu.Positioner side="top" align="start" sideOffset={6} className="z-50 outline-none">
          <Menu.Popup render={popup} className="origin-(--transform-origin) material-menu w-60 p-1 outline-none">
            <div className="px-2 py-1.5">
              <p className="truncate text-label-14">{member.name}</p>
              <p className="truncate text-label-12 text-muted">{host}</p>
            </div>
            <Menu.Separator className="my-1 h-px bg-line" />
            <Menu.Group>
              <Menu.GroupLabel className={heading}>{t("Language", "语言")}</Menu.GroupLabel>
              <Menu.RadioGroup value={lang} onValueChange={(v) => setLang(v as Lang)}>
                {radio("en", "English", <Languages size={15} aria-hidden="true" />)}
                {radio("zh", "中文", <Languages size={15} aria-hidden="true" />)}
              </Menu.RadioGroup>
            </Menu.Group>
            <Menu.Separator className="my-1 h-px bg-line" />
            <Menu.Group>
              <Menu.GroupLabel className={heading}>{t("Appearance", "外观")}</Menu.GroupLabel>
              <Menu.RadioGroup value={scheme} onValueChange={(v) => setScheme(v as Scheme)}>
                {radio("system", t("System", "跟随系统"), <Monitor size={15} aria-hidden="true" />)}
                {radio("light", t("Light", "浅色"), <Sun size={15} aria-hidden="true" />)}
                {radio("dark", t("Dark", "深色"), <Moon size={15} aria-hidden="true" />)}
              </Menu.RadioGroup>
            </Menu.Group>
            <Menu.Separator className="my-1 h-px bg-line" />
            <Menu.Item className={`${item} text-danger`} onClick={session.signOut}>
              <LogOut size={15} aria-hidden="true" />
              {t("Sign out", "退出")}
            </Menu.Item>
          </Menu.Popup>
        </Menu.Positioner>
      </Menu.Portal>
        )}
      </AnimatePresence>
    </Menu.Root>
  );
}
