import { useMutation } from "@tanstack/react-query";
import { useState } from "react";

import { Input } from "@/components/ui/input";

// InlineNumber edits a whole number in a table cell and saves it when the
// field loses focus; a failed save puts the old value back, and the
// console's toaster says why.
export function InlineNumber({ value = 0, save, label, max = 2147483647 }: { value?: number; save: (n: number) => Promise<unknown>; label: string; max?: number }) {
  const [draft, setDraft] = useState(String(value));
  const [last, setLast] = useState(value);
  if (value !== last) {
    setLast(value);
    setDraft(String(value));
  }
  const saving = useMutation({ mutationFn: save, onError: () => setDraft(String(value)) });
  return (
    <Input
      type="number"
      inputMode="numeric"
      aria-label={label}
      min={0}
      max={max}
      step={1}
      value={draft}
      disabled={saving.isPending}
      onChange={(e) => setDraft(e.target.value)}
      onBlur={() => {
        const n = Number(draft);
        if (draft === "" || !Number.isInteger(n) || n < 0 || n > max) setDraft(String(value));
        else if (n !== value) saving.mutate(n);
      }}
      className="h-7 w-16 tabular-nums sm:w-20"
    />
  );
}
