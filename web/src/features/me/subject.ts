import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";
import type { Budget } from "@/lib/api";

// useSubjectName names what a member's own budgets are of. They name it by ID;
// the signed-in key knows the names of its own member, key and application.
export function useSubjectName(): (b: Budget) => string {
  const { t } = useTranslation();
  const { me } = useSession();
  return (b) => {
    const [kind, id] = b.subject.split(":");
    if (b.name) return b.name;
    if (kind === "member" && id === me.member.id) return me.member.name;
    if (kind === "key" && id === me.key?.id) return `${t("common.key")} ${me.key.name || id}`;
    if (kind === "application" && id === me.application?.id) return `${t("common.application")} ${me.application.name}`;
    return `${kind} ${id.slice(0, 8)}`;
  };
}
