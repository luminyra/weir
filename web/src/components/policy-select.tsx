import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { policiesQuery } from "@/lib/queries";

// PolicySelect picks a content policy by ID, or none.
export function PolicySelect({ id, value, onChange }: { id: string; value: string; onChange: (value: string) => void }) {
  const { t } = useTranslation();
  const policies = useQuery(policiesQuery);
  const items = [{ value: "", label: t("common.none") }, ...(policies.data ?? []).map((p) => ({ value: p.id, label: p.name, detail: p.disabled ? t("common.off") : undefined }))];
  // One that is still loading, or gone, stays chosen.
  if (value && !items.some((i) => i.value === value)) items.push({ value, label: value });
  return <SelectDropdown id={id} items={items} value={value} onChange={onChange} />;
}

// PolicyName is the name of a content policy.
export function PolicyName({ id }: { id?: string }) {
  const { t } = useTranslation();
  const policies = useQuery({ ...policiesQuery, enabled: !!id });
  if (!id) return t("common.none");
  const p = policies.data?.find((x) => x.id === id);
  return p ? p.name + (p.disabled ? ` (${t("common.off")})` : "") : id;
}
