import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { Input } from "@luminyra/console/ui/input";
import { useMutation } from "@tanstack/react-query";
import { useState } from "react";

// InlineDecimal edits a decimal kept as text, such as a price rate, in a
// table cell, as InlineNumber edits a whole number: plain text until
// pointed at or focused, Enter or leaving saves, Escape puts it back.
// Empty saves "" (the default, shown as placeholder); text valid rejects
// is put back.
export function InlineDecimal({ value = "", save, label, valid, placeholder, suffix }: { value?: string; save: (v: string) => Promise<unknown>; label: string; valid: (v: string) => boolean; placeholder?: string; suffix?: string }) {
  const [draft, setDraft] = useState(value);
  useResetOn(value, setDraft);
  const saving = useMutation({ mutationFn: save, onError: () => setDraft(value) });
  return (
    <span className="relative inline-flex items-center">
      <Input
        inputMode="decimal"
        aria-label={label}
        title={label}
        value={draft}
        placeholder={placeholder}
        disabled={saving.isPending}
        spellCheck={false}
        autoComplete="off"
        onChange={(e) => setDraft(e.target.value)}
        onFocus={(e) => e.currentTarget.select()}
        onKeyDown={(e) => {
          if (e.key === "Enter") e.currentTarget.blur();
          if (e.key === "Escape") {
            setDraft(value);
            requestAnimationFrame(() => (e.target as HTMLInputElement).blur());
          }
        }}
        onBlur={() => {
          const v = draft.trim();
          if (v !== "" && !valid(v)) setDraft(value);
          else if (v === "" ? value !== "" : Number(v) !== Number(value)) saving.mutate(v);
          else setDraft(value);
        }}
        className="h-8 w-[4.5rem] max-sm:w-24 max-sm:text-sm border-transparent bg-transparent px-2 tabular-nums shadow-none! placeholder:text-muted-foreground hover:border-input focus-visible:border-ring focus-visible:bg-card dark:bg-transparent"
      />
      {suffix && draft !== "" && (
        <span aria-hidden="true" className="pointer-events-none absolute left-2 text-sm text-muted-foreground tabular-nums">
          <span className="invisible">{draft}</span>
          {suffix}
        </span>
      )}
    </span>
  );
}
