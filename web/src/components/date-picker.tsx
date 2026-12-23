import { Button } from "@luminyra/console/ui/button";
import { Calendar } from "@luminyra/console/ui/calendar";
import { Popover, PopoverContent, PopoverTrigger } from "@luminyra/console/ui/popover";
import { CalendarDays, X } from "lucide-react";
import { useState } from "react";
import type { DateRange, Locale } from "react-day-picker";
import { enUS, zhCN } from "react-day-picker/locale";
import { useTranslation } from "react-i18next";

import { fromDay, toDay } from "@/lib/format";

function useCalendarLocale(): Locale {
  const { i18n } = useTranslation();
  return i18n.resolvedLanguage === "zh" ? zhCN : enUS;
}

function label(day: string, locale: Locale): string {
  return fromDay(day).toLocaleDateString(locale.code, { year: "numeric", month: "short", day: "numeric" });
}

// DatePicker picks a day, as YYYY-MM-DD, from shadcn's calendar in a
// popover; from bounds it below.
export function DatePicker({ id, value, onChange, from, placeholder, clearable }: { id?: string; value: string; onChange: (day: string) => void; from?: string; placeholder: string; clearable?: boolean }) {
  const { t } = useTranslation();
  const locale = useCalendarLocale();
  const [open, setOpen] = useState(false);
  const day = value ? fromDay(value) : undefined;
  return (
    <div className="relative">
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger render={<Button id={id} variant="outline" className="w-full justify-start font-normal data-[empty=true]:text-muted-foreground" data-empty={!value} />}>
          <CalendarDays />
          <span className="truncate tabular-nums">{value ? label(value, locale) : placeholder}</span>
        </PopoverTrigger>
        <PopoverContent aria-label={placeholder} className="w-auto p-0" align="start">
          <Calendar
            mode="single"
            locale={locale}
            selected={day}
            defaultMonth={day}
            disabled={from ? { before: fromDay(from) } : undefined}
            onSelect={(d) => {
              if (d) onChange(toDay(d));
              setOpen(false);
            }}
          />
        </PopoverContent>
      </Popover>
      {clearable && value && (
        <Button variant="ghost" size="icon-xs" aria-label={t("common.clear")} onClick={() => onChange("")} className="absolute top-1/2 right-1.5 -translate-y-1/2">
          <X />
        </Button>
      )}
    </div>
  );
}

// DateRangePicker picks a range of days, inclusive, from a two-month
// calendar; days after the last one allowed stay off.
export function DateRangePicker({ from, to, onChange, last, label: name }: { from: string; to: string; onChange: (from: string, to: string) => void; last?: string; label: string }) {
  const locale = useCalendarLocale();
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<DateRange>();
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setDraft(undefined);
        setOpen(next);
      }}
    >
      <PopoverTrigger render={<Button variant="outline" aria-label={name} className="justify-start font-normal" />}>
        <CalendarDays />
        <span className="tabular-nums">
          {label(from, locale)} – {label(to, locale)}
        </span>
      </PopoverTrigger>
      <PopoverContent aria-label={name} className="w-auto p-0" align="start">
        <Calendar
          mode="range"
          locale={locale}
          numberOfMonths={2}
          defaultMonth={fromDay(from)}
          selected={draft ?? { from: fromDay(from), to: fromDay(to) }}
          disabled={last ? { after: fromDay(last) } : undefined}
          onSelect={(range, picked) => {
            // The first click starts a new range; the second ends it.
            if (!draft) {
              setDraft({ from: picked, to: undefined });
              return;
            }
            const start = range?.from ?? picked;
            const end = range?.to ?? start;
            onChange(toDay(start), toDay(end));
            setDraft(undefined);
            setOpen(false);
          }}
        />
      </PopoverContent>
    </Popover>
  );
}
