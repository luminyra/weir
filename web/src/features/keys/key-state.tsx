import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import type { Key } from "@/lib/api";
import { relative } from "@/lib/format";

// KeyState says whether a key still works, and until when.
export function KeyState({ k }: { k: Key }) {
  const { t } = useTranslation();
  if (k.revoked_at) return <Badge variant="destructive">{t("keys.revoked")}</Badge>;
  if (k.expires_at && new Date(k.expires_at) < new Date()) return <Badge variant="destructive">{t("keys.expired")}</Badge>;
  if (k.expires_at) return <Badge variant="warning">{t("keys.expires", { when: relative(k.expires_at) })}</Badge>;
  return <Badge variant="success">{t("keys.active")}</Badge>;
}
