import { useTranslation } from "react-i18next";

// useLabel names one of weir's own words, such as an audit entry's action, in
// the console's language: label("audit.actions", "update"). A word the console
// does not know, as from a newer weir, is shown as it is.
export function useLabel(): (group: string, word: string) => string {
  const { t, i18n } = useTranslation();
  return (group, word) => {
    const key = `${group}.${word}`;
    return i18n.exists(key) ? t(key as "common.none") : word;
  };
}
