import { createContext, type ReactNode, useCallback, useContext, useEffect, useState } from "react";
import { flushSync } from "react-dom";

export type Theme = "system" | "light" | "dark";

// Accent is the theme color: weir's butter, a preset of styles.css, or a
// custom color.
export const accents = ["butter", "ocean", "violet", "teal", "emerald", "orange", "pink", "graphite", "custom"] as const;
export type Accent = (typeof accents)[number];

const storageKey = "weir.scheme";
const accentKey = "weir.accent";
const customKey = "weir.accent.custom";
const hex = /^#[0-9a-f]{6}$/i;
export const defaultCustom = "#6366f1";

type SetTheme = (theme: Theme, from?: { x: number; y: number }) => void;

type SetAccent = (accent: Accent, from?: { x: number; y: number }) => void;

interface ThemeState {
  theme: Theme;
  setTheme: SetTheme;
  accent: Accent;
  setAccent: SetAccent;
  // custom is the custom color; setCustom picks it and the custom accent,
  // at once, so that a color picker previews as it is dragged.
  custom: string;
  setCustom: (color: string) => void;
}

const ThemeContext = createContext<ThemeState | null>(null);

// apply sets the .light or .dark class a picked scheme forces; the system
// scheme sets neither and Luminyra's tokens follow the system.
function apply(theme: Theme) {
  const root = document.documentElement;
  root.classList.remove("light", "dark");
  if (theme !== "system") root.classList.add(theme);
}

// applyAccent sets data-accent on <html> (none for the butter) and the
// custom color as a CSS variable through the DOM, which the CSP allows.
function applyAccent(accent: Accent, custom: string) {
  const root = document.documentElement;
  if (accent === "butter") delete root.dataset.accent;
  else root.dataset.accent = accent;
  root.style.setProperty("--accent-custom", custom);
}

function read(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function savedAccent(): Accent {
  const a = read(accentKey);
  return (accents as readonly string[]).includes(a ?? "") ? (a as Accent) : "butter";
}

function savedCustom(): string {
  const c = read(customKey);
  return c && hex.test(c) ? c : defaultCustom;
}

// saved is the scheme picked before, or the system's.
function saved(): Theme {
  try {
    const s = localStorage.getItem(storageKey);
    return s === "light" || s === "dark" ? s : "system";
  } catch {
    return "system";
  }
}

// The picked scheme is applied as soon as this module loads, before
// anything renders, so a dark console never paints light first. (The
// CSP allows no inline script in index.html to do it earlier.)
apply(saved());
applyAccent(savedAccent(), savedCustom());

function isDark(theme: Theme): boolean {
  return theme === "dark" || (theme === "system" && matchMedia("(prefers-color-scheme: dark)").matches);
}

// ThemeProvider follows the system's color scheme unless one is picked.
// A change that flips light and dark is played as a view transition: the
// new scheme grows in a circle from where it was picked, or from the top
// right corner, where the toggle is. Browsers without view transitions,
// and systems that ask for reduced motion, switch at once. The animation
// runs through the Web Animations API, which the console's CSP allows.
export function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setState] = useState<Theme>(saved);
  const [accent, setAccentState] = useState<Accent>(savedAccent);
  const [custom, setCustomState] = useState(savedCustom);
  useEffect(() => {
    applyAccent(accent, custom);
    localStorage.setItem(accentKey, accent);
    localStorage.setItem(customKey, custom);
  }, [accent, custom]);
  // A new color grows in a circle from where it was picked, as a scheme does.
  const setAccent = useCallback<SetAccent>((next, from) => {
    const still = matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (!document.startViewTransition || still || !from) {
      setAccentState(next);
      return;
    }
    reveal(from, () => {
      flushSync(() => setAccentState(next));
      applyAccent(next, savedCustom());
    });
  }, []);
  const setCustom = useCallback((color: string) => {
    if (!hex.test(color)) return;
    setCustomState(color);
    setAccentState("custom");
  }, []);
  useEffect(() => {
    apply(theme);
    localStorage.setItem(storageKey, theme);
  }, [theme]);
  const setTheme = useCallback<SetTheme>(
    (next, from) => {
      const still = matchMedia("(prefers-reduced-motion: reduce)").matches;
      if (!document.startViewTransition || still || isDark(next) === isDark(theme)) {
        setState(next);
        return;
      }
      reveal(from ?? { x: innerWidth - 40, y: 36 }, () => {
        flushSync(() => setState(next));
        apply(next);
      });
    },
    [theme],
  );
  return <ThemeContext value={{ theme, setTheme, accent, setAccent, custom, setCustom }}>{children}</ThemeContext>;
}

// reveal plays change as a view transition: the new look grows in a
// circle from a point.
function reveal({ x, y }: { x: number; y: number }, change: () => void) {
  const r = Math.hypot(Math.max(x, innerWidth - x), Math.max(y, innerHeight - y));
  const transition = document.startViewTransition(change);
  void transition.ready.then(() => {
    document.documentElement.animate(
      { clipPath: [`circle(0px at ${x}px ${y}px)`, `circle(${r}px at ${x}px ${y}px)`] },
      { duration: 520, easing: "cubic-bezier(0.4, 0, 0.2, 1)", pseudoElement: "::view-transition-new(root)" },
    );
  });
}

export function useTheme() {
  const context = useContext(ThemeContext);
  if (!context) throw new Error("useTheme must be used within a ThemeProvider");
  return context;
}
