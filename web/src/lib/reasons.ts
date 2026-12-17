import { useTranslation } from "react-i18next";

import en from "@/locales/en.json";

type Reason = keyof typeof en.reasons;

function known(reason: string): reason is Reason {
  return Object.hasOwn(en.reasons, reason);
}

// useReason names why weir skipped, retried or waited for a target, or why
// a request failed; a reason the console does not know shows as weir
// sent it.
export function useReason(): (reason: string) => string {
  const { t } = useTranslation();
  return (reason) => (known(reason) ? t(`reasons.${reason}`) : reason);
}
