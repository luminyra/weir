import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { Plus, X } from "lucide-react";
import { useTranslation } from "react-i18next";

import { type KV, row } from "@/lib/kv";

// KVEditor edits a list of name-value pairs as rows: headers, options,
// the members a rewrite rule sets. An empty list shows only the add
// button. errors, keyed by row id, marks the values that are wrong and
// says why under them.
export function KVEditor({ rows, onChange, keyLabel, valueLabel, keyPlaceholder, valuePlaceholder, addLabel, numeric, errors }: { rows: KV[]; onChange: (rows: KV[]) => void; keyLabel: string; valueLabel: string; keyPlaceholder?: string; valuePlaceholder?: string; addLabel?: string; numeric?: boolean; errors?: Record<string, string> }) {
  const { t } = useTranslation();
  const set = (i: number, patch: Partial<KV>) => onChange(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  return (
    <div className="flex flex-col gap-2">
      {rows.length > 0 && (
        <div className="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)_2.5rem] gap-2 text-xs text-muted-foreground" aria-hidden="true">
          <span>{keyLabel}</span>
          <span>{valueLabel}</span>
        </div>
      )}
      {rows.map((r, i) => {
        const error = r.id ? errors?.[r.id] : undefined;
        const errorId = error ? `${r.id}-error` : undefined;
        return (
          <div key={r.id ?? i} className="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)_2.5rem] gap-2">
            <Input aria-label={keyLabel} value={r.key} placeholder={keyPlaceholder} spellCheck={false} autoComplete="off" className="font-mono text-[13px]" onChange={(e) => set(i, { key: e.target.value })} />
            <Input aria-label={valueLabel} aria-invalid={!!error} aria-describedby={errorId} value={r.value} placeholder={valuePlaceholder} spellCheck={false} autoComplete="off" inputMode={numeric ? "decimal" : undefined} className="font-mono text-[13px]" onChange={(e) => set(i, { value: e.target.value })} />
            <Button type="button" variant="ghost" size="icon" aria-label={t("common.remove")} onClick={() => onChange(rows.filter((_, j) => j !== i))}>
              <X />
            </Button>
            {error && (
              <p id={errorId} className="col-start-2 -mt-1 text-sm text-destructive">
                {error}
              </p>
            )}
          </div>
        );
      })}
      <div>
        <Button type="button" size="sm" variant="outline" onClick={() => onChange([...rows, row()])}>
          <Plus />
          {addLabel ?? t("common.add")}
        </Button>
      </div>
    </div>
  );
}
