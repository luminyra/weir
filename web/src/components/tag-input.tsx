import { TagInput as Tags } from "@luminyra/console/tag-input";
import type { ComponentProps } from "react";
import { useTranslation } from "react-i18next";

// TagInput is a list of names in which * stands for everything.
export function TagInput(props: Omit<ComponentProps<typeof Tags<string>>, "show">) {
  const { t } = useTranslation();
  return <Tags {...props} show={(tag) => (tag === "*" ? <span className="font-sans">{t("common.everything")}</span> : tag)} />;
}
