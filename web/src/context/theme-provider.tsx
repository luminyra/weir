import { createContext, type ReactNode, useCallback, useContext, useEffect, useState } from "react";
import { flushSync } from "react-dom";

export type Theme = "system" | "light" | "dark";

const storageKey = "weir.scheme";

type SetTheme = (theme: Theme, from?: { x: number; y: number }) => void;

const ThemeContext = createContext<{ theme: Theme; setTheme: SetTheme } | null>(null);

// apply sets the .light or .dark class a picked scheme forces; the system
// scheme sets neither and Luminyra's tokens follow the system.
function apply(theme: Theme) {
  const root = document.documentElement;
  root.classList.remove("light", "dark");
  if (theme !== "system") root.classList.add(theme);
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
      const x = from?.x ?? innerWidth - 40;
      const y = from?.y ?? 36;
      const r = Math.hypot(Math.max(x, innerWidth - x), Math.max(y, innerHeight - y));
      const transition = document.startViewTransition(() => {
        flushSync(() => setState(next));
        apply(next);
      });
      void transition.ready.then(() => {
        document.documentElement.animate(
          { clipPath: [`circle(0px at ${x}px ${y}px)`, `circle(${r}px at ${x}px ${y}px)`] },
          { duration: 520, easing: "cubic-bezier(0.4, 0, 0.2, 1)", pseudoElement: "::view-transition-new(root)" },
        );
      });
    },
    [theme],
  );
  return <ThemeContext value={{ theme, setTheme }}>{children}</ThemeContext>;
}

export function useTheme() {
  const context = useContext(ThemeContext);
  if (!context) throw new Error("useTheme must be used within a ThemeProvider");
  return context;
}
