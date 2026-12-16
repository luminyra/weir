import { Autocomplete } from "@base-ui/react/autocomplete";
import { Checkbox } from "@base-ui/react/checkbox";
import { Combobox } from "@base-ui/react/combobox";
import { NumberField } from "@base-ui/react/number-field";
import { Popover } from "@base-ui/react/popover";
import { Select as BaseSelect } from "@base-ui/react/select";
import { Switch as BaseSwitch } from "@base-ui/react/switch";
import { Toggle } from "@base-ui/react/toggle";
import { ToggleGroup } from "@base-ui/react/toggle-group";
import { DayPicker } from "@daypicker/react";
import { enUS } from "@daypicker/react/locale/en-US";
import { zhCN } from "@daypicker/react/locale/zh-CN";
import { CalendarDays, Check as CheckIcon, ChevronDown, ChevronLeft, ChevronRight, ChevronsUpDown, ChevronUp, X } from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import { type ReactNode, useCallback, useContext, useId, useState } from "react";

import { LangContext, useT } from "../lib/lang";
import { ErrorNote, focus } from "./display";
import { keptPopup, popup as animated } from "./motion";

// Field labels a control. The hint sits outside the label, so the
// control's accessible name is the label alone.
export function Field({ label, hint, children }: { label: string; hint?: ReactNode; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1.5">
      <label className="flex flex-col gap-1.5">
        <span className="text-label-12 text-muted">{label}</span>
        {children}
      </label>
      {hint && <span className="text-label-12 text-muted">{hint}</span>}
    </div>
  );
}

// Controls fill their container; size them with a wrapper.
const surface = "rounded-sm bg-sunk text-ink shadow-base transition-shadow";
const control = `w-full ${surface} px-3 placeholder:text-muted ${focus} disabled:opacity-60`;
const height = (compact?: boolean) => (compact ? "h-7 text-label-12" : "h-9 text-copy-14");

export function Input({ compact, className = "", ...props }: React.InputHTMLAttributes<HTMLInputElement> & { compact?: boolean }) {
  return <input {...props} className={`${control} ${height(compact)} ${className}`} />;
}

export function TextArea({ tall, ...props }: React.TextareaHTMLAttributes<HTMLTextAreaElement> & { tall?: boolean }) {
  return (
    <textarea
      {...props}
      className={`w-full ${surface} p-3 font-mono text-[13px] leading-5 ${focus} ${tall ? "min-h-80" : "min-h-28"}`}
    />
  );
}

export type Option = string | [value: string, label: string];

interface Item {
  value: string;
  label: string;
}

const item = (o: Option): Item => (typeof o === "string" ? { value: o, label: o } : { value: o[0], label: o[1] });

interface ChoiceProps {
  options: Option[];
  value: string;
  onValueChange: (value: string) => void;
  disabled?: boolean;
  required?: boolean;
  compact?: boolean;
  placeholder?: string;
  "aria-label"?: string;
}

const popup = "origin-(--transform-origin) material-menu max-h-(--available-height) overflow-y-auto p-1 outline-none";
const row = "flex h-8 cursor-default items-center gap-2 rounded-[6px] px-2 text-copy-14 outline-none select-none data-highlighted:bg-neutral-200 data-disabled:opacity-50";

// Select picks one of a few options.
export function Select({ options, value, onValueChange, disabled, required, compact, placeholder, "aria-label": label }: ChoiceProps) {
  const items = options.map(item);
  // A select's popup stays mounted after it first opens: it enters through
  // AnimatePresence the first time and animates on open state after that,
  // as Base UI's Motion guide shows.
  const [open, setOpen] = useState(false);
  const [mounted, setMounted] = useState(false);
  const positioner = useCallback(() => setMounted(true), []);
  return (
    <BaseSelect.Root items={items} value={value} onValueChange={(v) => onValueChange(String(v ?? ""))} disabled={disabled} required={required} open={open} onOpenChange={setOpen}>
      <BaseSelect.Trigger aria-label={label} className={`${control} ${height(compact)} flex cursor-pointer items-center justify-between gap-2 text-left data-popup-open:bg-neutral-200`}>
        <BaseSelect.Value placeholder={placeholder ?? "—"} className="truncate data-placeholder:text-muted" />
        <BaseSelect.Icon className="shrink-0 text-muted">
          <ChevronsUpDown size={14} aria-hidden="true" />
        </BaseSelect.Icon>
      </BaseSelect.Trigger>
      <AnimatePresence>
        {(open || mounted) && (
      <BaseSelect.Portal>
        <BaseSelect.Positioner ref={positioner} alignItemWithTrigger={false} sideOffset={4} className="z-50 outline-none">
          <BaseSelect.Popup render={mounted ? keptPopup : animated} className={`${popup} min-w-(--anchor-width)`}>
            <BaseSelect.List>
              {items.map((o) => (
                <BaseSelect.Item key={o.value} value={o.value} className={`${row} justify-between`}>
                  <BaseSelect.ItemText className="truncate">{o.label}</BaseSelect.ItemText>
                  <BaseSelect.ItemIndicator className="text-accent-ink">
                    <CheckIcon size={14} aria-hidden="true" />
                  </BaseSelect.ItemIndicator>
                </BaseSelect.Item>
              ))}
            </BaseSelect.List>
          </BaseSelect.Popup>
        </BaseSelect.Positioner>
      </BaseSelect.Portal>
        )}
      </AnimatePresence>
    </BaseSelect.Root>
  );
}

// Combo picks one of many options, filtered as you type: members,
// providers, routes. An option with an empty value becomes the placeholder.
export function Combo({ options, value, onValueChange, disabled, required, compact, placeholder, "aria-label": label }: ChoiceProps) {
  const t = useT();
  const all = options.map(item);
  const blank = all.find((o) => o.value === "");
  const items = all.filter((o) => o.value !== "");
  const selected = items.find((o) => o.value === value) ?? null;
  const [open, setOpen] = useState(false);
  return (
    <Combobox.Root items={items} value={selected} onValueChange={(v: Item | null) => onValueChange(v?.value ?? "")} disabled={disabled} required={required} autoHighlight open={open} onOpenChange={setOpen}>
      <Combobox.InputGroup className={`${surface} ${height(compact)} relative flex w-full items-center focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-focus`}>
        <Combobox.Input aria-label={label} placeholder={placeholder ?? blank?.label} className="h-full min-w-0 flex-1 bg-transparent pr-14 pl-3 outline-none placeholder:text-muted" />
        <div className="absolute right-1 flex items-center">
          {selected && (
            <Combobox.Clear aria-label={t("Clear", "清除")} className="flex size-6 cursor-pointer items-center justify-center rounded-[5px] text-muted hover:bg-neutral-200 hover:text-ink">
              <X size={13} aria-hidden="true" />
            </Combobox.Clear>
          )}
          <Combobox.Trigger aria-label={t("Show options", "展开选项")} className="flex size-6 cursor-pointer items-center justify-center rounded-[5px] text-muted hover:bg-neutral-200 hover:text-ink">
            <ChevronsUpDown size={14} aria-hidden="true" />
          </Combobox.Trigger>
        </div>
      </Combobox.InputGroup>
      <AnimatePresence>
        {open && (
      <Combobox.Portal keepMounted>
        <Combobox.Positioner sideOffset={4} className="z-50 outline-none">
          <Combobox.Popup render={animated} className={`${popup} w-(--anchor-width) max-h-[min(20rem,var(--available-height))]`}>
            <Combobox.Empty className="px-2 py-3 text-copy-14 text-muted empty:hidden">{t("No matches.", "没有匹配项。")}</Combobox.Empty>
            <Combobox.List>
              {(o: Item) => (
                <Combobox.Item key={o.value} value={o} className={`${row} justify-between`}>
                  <span className="truncate">{o.label}</span>
                  <Combobox.ItemIndicator className="text-accent-ink">
                    <CheckIcon size={14} aria-hidden="true" />
                  </Combobox.ItemIndicator>
                </Combobox.Item>
              )}
            </Combobox.List>
          </Combobox.Popup>
        </Combobox.Positioner>
      </Combobox.Portal>
        )}
      </AnimatePresence>
    </Combobox.Root>
  );
}

// Suggestion is a value Suggest offers, with a detail shown beside it.
export interface Suggestion {
  value: string;
  detail?: ReactNode;
}

// Suggest is a text input that offers values as you type, such as the
// upstream models weir knows; any other text is kept as typed.
export function Suggest({ items, value, onValueChange, required, compact, placeholder, "aria-label": label }: { items: Suggestion[]; value: string; onValueChange: (value: string) => void; required?: boolean; compact?: boolean; placeholder?: string; "aria-label"?: string }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  return (
    <Autocomplete.Root items={items} value={value} onValueChange={(v) => onValueChange(v)} itemToStringValue={(s: Suggestion) => s.value} openOnInputClick open={open} onOpenChange={setOpen} limit={50}>
      <Autocomplete.Input aria-label={label} required={required} placeholder={placeholder} spellCheck={false} className={`${control} ${height(compact)} font-mono text-[13px]`} />
      <AnimatePresence>
        {open && items.length > 0 && (
          <Autocomplete.Portal keepMounted>
            <Autocomplete.Positioner sideOffset={4} align="start" className="z-50 outline-none">
              <Autocomplete.Popup render={animated} className={`${popup} w-max min-w-(--anchor-width) max-w-[min(32rem,var(--available-width))] max-h-[min(20rem,var(--available-height))]`}>
                <Autocomplete.Empty className="px-2 py-3 text-copy-14 text-muted empty:hidden">{t("No known model matches; the text is kept as typed.", "没有匹配的已知模型，将按输入原样使用。")}</Autocomplete.Empty>
                <Autocomplete.List>
                  {(s: Suggestion) => (
                    <Autocomplete.Item key={s.value} value={s} className={`${row} justify-between gap-4`}>
                      <span className="truncate font-mono text-[13px]">{s.value}</span>
                      {s.detail && <span className="shrink-0 text-label-12 text-muted tabular-nums">{s.detail}</span>}
                    </Autocomplete.Item>
                  )}
                </Autocomplete.List>
              </Autocomplete.Popup>
            </Autocomplete.Positioner>
          </Autocomplete.Portal>
        )}
      </AnimatePresence>
    </Autocomplete.Root>
  );
}

export function Check({ label, checked, onCheckedChange, disabled }: { label: ReactNode; checked: boolean; onCheckedChange: (checked: boolean) => void; disabled?: boolean }) {
  return (
    <label className={`inline-flex items-center gap-2 text-label-14 ${disabled ? "opacity-60" : "cursor-pointer"}`}>
      <Checkbox.Root
        checked={checked}
        onCheckedChange={(c) => onCheckedChange(c)}
        disabled={disabled}
        className={`${focus} flex size-4 shrink-0 items-center justify-center rounded-[4px] bg-sunk shadow-base transition-colors data-checked:bg-accent data-checked:text-on-accent`}
      >
        <Checkbox.Indicator keepMounted className="flex" render={(props, state) => <motion.span {...(props as object)} initial={false} animate={{ scale: state.checked ? 1 : 0.4, opacity: state.checked ? 1 : 0 }} transition={{ duration: 0.14 }} />}>
          <CheckIcon size={12} strokeWidth={3} aria-hidden="true" />
        </Checkbox.Indicator>
      </Checkbox.Root>
      {label}
    </label>
  );
}

// Switch turns a setting on or off at once.
export function Switch({ label, checked, onCheckedChange, disabled }: { label: ReactNode; checked: boolean; onCheckedChange: (checked: boolean) => void; disabled?: boolean }) {
  return (
    <label className={`inline-flex items-center gap-2.5 text-label-14 ${disabled ? "opacity-60" : "cursor-pointer"}`}>
      <BaseSwitch.Root
        checked={checked}
        onCheckedChange={(c) => onCheckedChange(c)}
        disabled={disabled}
        className={`${focus} relative flex h-5 w-9 shrink-0 items-center rounded-full bg-neutral-400 p-0.5 transition-colors duration-150 data-checked:bg-accent`}
      >
        <BaseSwitch.Thumb className="size-4 rounded-full bg-white shadow-base" render={(props, state) => <motion.span {...(props as object)} initial={false} animate={{ x: state.checked ? 16 : 0 }} transition={{ type: "spring", stiffness: 700, damping: 40 }} />} />
      </BaseSwitch.Root>
      {label}
    </label>
  );
}

interface NumberProps {
  value: number | string | null | undefined;
  onValueChange: (value: number | null) => void;
  min?: number;
  max?: number;
  step?: number;
  compact?: boolean;
  disabled?: boolean;
  required?: boolean;
  placeholder?: string;
  "aria-label"?: string;
  onBlur?: () => void;
}

// NumberInput takes whole numbers with steppers in place of the browser's
// spinners; arrow keys and the steppers move by step within min and max.
export function NumberInput({ value, onValueChange, min, max, step = 1, compact, disabled, required, placeholder, "aria-label": label, onBlur }: NumberProps) {
  const t = useT();
  const n = value === "" || value === null || value === undefined ? null : Number(value);
  const stepper = "flex flex-1 cursor-pointer items-center justify-center px-1.5 text-muted hover:bg-neutral-200 hover:text-ink data-disabled:opacity-40";
  return (
    <NumberField.Root value={Number.isFinite(n) ? n : null} onValueChange={(v) => onValueChange(v)} min={min} max={max} step={step} disabled={disabled} required={required} format={{ useGrouping: false, maximumFractionDigits: 0 }}>
      <NumberField.Group className={`${surface} ${height(compact)} flex w-full items-stretch overflow-hidden focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-focus`}>
        <NumberField.Input aria-label={label} placeholder={placeholder} onBlur={onBlur} className="min-w-0 flex-1 bg-transparent px-3 tabular-nums outline-none placeholder:text-muted" />
        <div className="flex w-6 flex-col border-l border-line">
          <NumberField.Increment aria-label={t("Increase", "增加")} className={stepper}>
            <ChevronUp size={11} aria-hidden="true" />
          </NumberField.Increment>
          <NumberField.Decrement aria-label={t("Decrease", "减少")} className={`${stepper} border-t border-line`}>
            <ChevronDown size={11} aria-hidden="true" />
          </NumberField.Decrement>
        </div>
      </NumberField.Group>
    </NumberField.Root>
  );
}

// InlineNumber edits a number in a table cell and saves it when the field
// loses focus; a failed save puts the old value back and says why.
export function InlineNumber({ value = 0, save, label, max = 2147483647 }: { value?: number; save: (n: number) => Promise<void>; label: string; max?: number }) {
  const [draft, setDraft] = useState<number | null>(value);
  const [last, setLast] = useState(value);
  const [error, setError] = useState<Error | null>(null);
  const [pending, setPending] = useState(false);
  if (value !== last) {
    setLast(value);
    setDraft(value);
  }
  return (
    <div className="flex w-28 flex-col gap-1">
      <NumberInput
        compact
        aria-label={label}
        min={0}
        max={max}
        value={draft}
        disabled={pending}
        onValueChange={setDraft}
        onBlur={async () => {
          if (draft === null || draft === value) {
            setDraft(value);
            return;
          }
          setError(null);
          setPending(true);
          try {
            await save(draft);
          } catch (cause) {
            setError(cause instanceof Error ? cause : new Error(String(cause)));
            setDraft(value);
          } finally {
            setPending(false);
          }
        }}
      />
      <ErrorNote error={error} />
    </div>
  );
}

// DateInput picks a day, as YYYY-MM-DD, from a calendar; min and max bound
// it the same way.
export function DateInput({ value, onValueChange, min, max, placeholder, clearable }: { value: string; onValueChange: (day: string) => void; min?: string; max?: string; placeholder?: string; clearable?: boolean }) {
  const t = useT();
  const { lang } = useContext(LangContext);
  const [open, setOpen] = useState(false);
  const day = value ? fromDay(value) : undefined;
  const disabled = [...(min ? [{ before: fromDay(min) }] : []), ...(max ? [{ after: fromDay(max) }] : [])];
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      <div className="relative">
        <Popover.Trigger className={`${control} ${height()} flex cursor-pointer items-center gap-2 text-left data-popup-open:bg-neutral-200`}>
          <CalendarDays size={15} className="shrink-0 text-muted" aria-hidden="true" />
          <span className={`flex-1 truncate tabular-nums ${value ? "" : "text-muted"}`}>{value ? format(value, lang) : (placeholder ?? t("Pick a day", "选择日期"))}</span>
        </Popover.Trigger>
        {clearable && value && (
          <button type="button" aria-label={t("Clear", "清除")} onClick={() => onValueChange("")} className="absolute top-1/2 right-1.5 flex size-6 -translate-y-1/2 cursor-pointer items-center justify-center rounded-[5px] text-muted hover:bg-neutral-200 hover:text-ink">
            <X size={13} aria-hidden="true" />
          </button>
        )}
      </div>
      <AnimatePresence>
        {open && (
      <Popover.Portal keepMounted>
        <Popover.Positioner sideOffset={4} align="start" className="z-50">
          <Popover.Popup render={animated} className="origin-(--transform-origin) material-menu p-3 outline-none">
            <DayPicker
              mode="single"
              locale={lang === "zh" ? zhCN : enUS}
              selected={day}
              defaultMonth={day}
              disabled={disabled}
              onSelect={(d) => {
                if (d) onValueChange(toDay(d));
                setOpen(false);
              }}
              components={{ Chevron: ({ orientation }) => (orientation === "left" ? <ChevronLeft size={16} /> : <ChevronRight size={16} />) }}
              classNames={{
                root: "text-copy-14",
                months: "relative",
                month_caption: "flex h-8 items-center px-1 text-label-14",
                nav: "absolute top-0 right-0 flex gap-1",
                button_previous: "flex size-8 cursor-pointer items-center justify-center rounded-sm text-muted hover:bg-neutral-200 hover:text-ink disabled:opacity-30",
                button_next: "flex size-8 cursor-pointer items-center justify-center rounded-sm text-muted hover:bg-neutral-200 hover:text-ink disabled:opacity-30",
                month_grid: "mt-2 border-collapse",
                weekday: "size-9 text-label-12 font-normal text-muted",
                day: "p-0 text-center",
                day_button: `${focus} size-9 cursor-pointer rounded-sm tabular-nums transition-colors hover:bg-neutral-200 disabled:cursor-default disabled:hover:bg-transparent`,
                selected: "[&>button]:bg-accent [&>button]:text-on-accent [&>button]:hover:bg-accent-hover",
                today: "[&>button]:font-semibold [&>button]:text-accent-ink",
                outside: "text-muted opacity-50",
                disabled: "opacity-30",
              }}
            />
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
        )}
      </AnimatePresence>
    </Popover.Root>
  );
}

// Days are calendar dates without a zone: they go through local midnight
// so the calendar shows the same day the string names.
function fromDay(day: string): Date {
  const [y, m, d] = day.split("-").map(Number);
  return new Date(y, m - 1, d);
}

function toDay(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

function format(day: string, lang: string): string {
  return fromDay(day).toLocaleDateString(lang === "zh" ? "zh-CN" : "en", { year: "numeric", month: "short", day: "numeric" });
}

// Segmented picks one of a few views, such as a chart's measure; the
// highlight slides to the chosen one.
export function Segmented<K extends string>({ value, onValueChange, options, "aria-label": label }: { value: K; onValueChange: (k: K) => void; options: [K, ReactNode][]; "aria-label"?: string }) {
  const id = useId();
  return (
    <ToggleGroup
      aria-label={label}
      value={[value]}
      onValueChange={(v) => v[0] && onValueChange(v[0] as K)}
      className="inline-flex gap-0.5 rounded-sm bg-neutral-200 p-0.5"
    >
      {options.map(([k, text]) => (
        <Toggle key={k} value={k} className={`${focus} relative h-7 cursor-pointer rounded-[6px] px-2.5 text-label-12 text-muted transition-colors hover:text-ink data-[pressed]:text-ink`}>
          {value === k && <motion.span layoutId={`seg-${id}`} className="absolute inset-0 rounded-[6px] bg-surface shadow-base" transition={{ type: "spring", bounce: 0.15, duration: 0.3 }} />}
          <span className="relative">{text}</span>
        </Toggle>
      ))}
    </ToggleGroup>
  );
}
