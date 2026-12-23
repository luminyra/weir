import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { Input } from "@luminyra/console/ui/input";
import { useMutation } from "@tanstack/react-query";
import { useState } from "react";

// InlineNumber edits a whole number in a table cell. It reads as plain
// text until pointed at or focused; Enter or leaving the field saves it,
// Escape puts it back. A failed save puts the old value back, and the
// console's toaster says why. zero, when given, is how 0 reads, such as
// "unlimited" for a concurrency limit.
export function InlineNumber({ value = 0, save, label, max = 2147483647, zero }: { value?: number; save: (n: number) => Promise<unknown>; label: string; max?: number; zero?: string }) {
  const [draft, setDraft] = useState(String(value));
  useResetOn(value, (v) => setDraft(String(v)));
  const saving = useMutation({ mutationFn: save, onError: () => setDraft(String(value)) });
  return (
    <Input
      type="number"
      inputMode="numeric"
      aria-label={label}
      min={0}
      max={max}
      step={1}
      title={label}
      value={draft === "0" && zero ? "" : draft}
      placeholder={zero}
      disabled={saving.isPending}
      onChange={(e) => setDraft(e.target.value === "" && zero ? "0" : e.target.value)}
      onFocus={(e) => e.currentTarget.select()}
      onKeyDown={(e) => {
        if (e.key === "Enter") e.currentTarget.blur();
        if (e.key === "Escape") {
          setDraft(String(value));
          requestAnimationFrame(() => (e.target as HTMLInputElement).blur());
        }
      }}
      onBlur={() => {
        const n = Number(draft);
        if (draft === "" || !Number.isInteger(n) || n < 0 || n > max) setDraft(String(value));
        else if (n !== value) saving.mutate(n);
      }}
      className="h-8 w-[4.5rem] placeholder-shown:w-[5.5rem] max-sm:w-24 max-sm:text-sm border-transparent bg-transparent px-2 tabular-nums shadow-none! [appearance:textfield] placeholder:text-muted-foreground hover:border-input focus-visible:border-ring focus-visible:bg-card dark:bg-transparent [&::-webkit-inner-spin-button]:appearance-none [&::-webkit-outer-spin-button]:appearance-none"
    />
  );
}
