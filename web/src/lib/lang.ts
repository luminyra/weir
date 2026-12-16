import { createContext, useContext } from "react";

export type Lang = "en" | "zh";

// Each string sits where it is used, in both languages: t("Routes", "路由").
export type T = (en: string, zh: string) => string;

export function initialLang(): Lang {
  const saved = localStorage.getItem("weir.lang");
  if (saved === "en" || saved === "zh") return saved;
  return navigator.language.toLowerCase().startsWith("zh") ? "zh" : "en";
}

export const LangContext = createContext<{ lang: Lang; setLang: (l: Lang) => void }>({
  lang: "en",
  setLang: () => {},
});

export function useT(): T {
  const { lang } = useContext(LangContext);
  return lang === "zh" ? (_en, zh) => zh : (en) => en;
}
