import { Segmented } from "@luminyra/console/segmented";
import { useLocation, useNavigate, useSearch } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { fromOf, presetOf, presets, type Range } from "@/lib/range";

// The pages whose range the top bar sets.
const ranged = new Set(["/", "/usage", "/me"]);

// RangeSelect picks the last 7, 30 or 90 days of the page's charts. A
// custom range, picked on the usage page, leaves none pressed.
export function RangeSelect() {
  const { t } = useTranslation();
  const pathname = useLocation({ select: (l) => l.pathname });
  const search: Range = useSearch({ strict: false });
  const navigate = useNavigate();
  if (!ranged.has(pathname)) return null;
  const current = presetOf(search);
  return (
    <Segmented
      label={t("range.label")}
      value={current ? String(current) : undefined}
      onChange={(v) => {
        const days = Number(v);
        if (days) void navigate({ to: ".", search: (prev: Range) => ({ ...prev, from: fromOf(days), to: undefined }), replace: true });
      }}
      items={presets.map((n) => ({ value: String(n), label: t("range.short", { count: n }), ariaLabel: t("range.last", { count: n }) }))}
    />
  );
}
