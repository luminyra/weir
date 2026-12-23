// Dates and numbers follow the console's language, which may not be the
// browser's. In the browser's own language its region is kept, as in en-GB.
let locale: string | undefined;

export function formatIn(lng: string, browser = globalThis.navigator?.language ?? "") {
  locale = browser.split("-")[0] === lng.split("-")[0] ? browser : lng;
}

// amount writes a plain number, such as a balance.
export function amount(n: number, digits?: number): string {
  return n.toLocaleString(locale, digits === undefined ? undefined : { maximumFractionDigits: digits });
}

// Amounts come as decimal strings in USD; they are shown, never summed
// in floating point beyond display.
export function money(v: string | number | undefined): string {
  if (v === undefined || v === "") return "—";
  const n = typeof v === "number" ? v : Number(v);
  if (!Number.isFinite(n)) return String(v);
  return "$" + n.toLocaleString(locale, { minimumFractionDigits: 2, maximumFractionDigits: n < 1 && n > 0 ? 4 : 2 });
}

export function count(n: number | undefined): string {
  if (n === undefined) return "—";
  // One decimal at most, and none when it is zero: 45M, 1.2M, 32k.
  const short = (v: number, unit: string) => Number(v.toFixed(1)).toString() + unit;
  if (Math.abs(n) >= 1e9) return short(n / 1e9, "B");
  if (Math.abs(n) >= 1e6) return short(n / 1e6, "M");
  if (Math.abs(n) >= 1e4) return short(n / 1e3, "k");
  return n.toLocaleString(locale);
}

export function time(v: string | undefined): string {
  if (!v) return "—";
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? v : d.toLocaleString(locale);
}

export function relative(v: string | undefined, now = Date.now()): string {
  if (!v) return "—";
  const s = Math.round((new Date(v).getTime() - now) / 1000);
  const abs = Math.abs(s);
  const fmt = new Intl.RelativeTimeFormat(locale, { numeric: "auto" });
  if (abs < 60) return fmt.format(s, "second");
  if (abs < 3600) return fmt.format(Math.round(s / 60), "minute");
  if (abs < 86400) return fmt.format(Math.round(s / 3600), "hour");
  return fmt.format(Math.round(s / 86400), "day");
}

// utcDay returns the UTC date n days before now as YYYY-MM-DD; weir
// groups usage by UTC day.
export function utcDay(n = 0, now = new Date()): string {
  const d = new Date(now);
  d.setUTCDate(d.getUTCDate() - n);
  return d.toISOString().slice(0, 10);
}

// dayAfter returns the next date, the exclusive end of a range.
export function dayAfter(day: string): string {
  const d = new Date(day + "T00:00:00Z");
  d.setUTCDate(d.getUTCDate() + 1);
  return d.toISOString().slice(0, 10);
}

// compactMoney writes an axis tick: $0, $12, $1.2k.
export function compactMoney(n: number): string {
  if (n === 0) return "$0";
  if (Math.abs(n) >= 1000) return "$" + (n / 1000).toFixed(n >= 10000 ? 0 : 1) + "k";
  if (Math.abs(n) < 1) return "$" + n.toFixed(2);
  return "$" + Math.round(n).toLocaleString(locale);
}

// millis writes a duration: 850 ms, 1.2 s, 2.5 min.
export function millis(ms: number | undefined): string {
  if (!ms) return "—";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 1 : 0)} s`;
  return `${(ms / 60_000).toFixed(1)} min`;
}

// percent writes a share: 0%, 0.4%, 12%.
export function percent(part: number, whole: number): string {
  if (!whole) return "—";
  const p = (part / whole) * 100;
  return p === 0 ? "0%" : p < 1 ? `${p.toFixed(1)}%` : `${Math.round(p)}%`;
}

// when writes a moment briefly: the time today, else the date and time,
// with the year only when it differs.
export function when(v: string | undefined, now = new Date()): string {
  if (!v) return "—";
  const d = new Date(v);
  if (Number.isNaN(d.getTime())) return v;
  const sameDay = d.toDateString() === now.toDateString();
  if (sameDay) return d.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  return d.toLocaleString(locale, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    ...(d.getFullYear() === now.getFullYear() ? {} : { year: "numeric" }),
  });
}

// days lists the UTC days from from to to, inclusive, as YYYY-MM-DD, the
// days weir groups usage by; quiet days stay as zeros rather than vanish.
export function days(from: string, to: string): string[] {
  const out: string[] = [];
  const d = new Date(from + "T00:00:00Z");
  const end = new Date(to + "T00:00:00Z");
  for (let i = 0; d <= end && i < 400; i++) {
    out.push(d.toISOString().slice(0, 10));
    d.setUTCDate(d.getUTCDate() + 1);
  }
  return out;
}

// shortDay writes a UTC day as "Dec 3", or in full for a tooltip.
export function shortDay(day: string, full = false): string {
  const d = new Date(day + "T00:00:00Z");
  if (Number.isNaN(d.getTime())) return day;
  return d.toLocaleDateString(locale, full ? { weekday: "short", month: "short", day: "numeric", timeZone: "UTC" } : { month: "short", day: "numeric", timeZone: "UTC" });
}

// Days in a date picker are calendar dates without a zone: they go
// through local midnight so the calendar shows the day the string names.
export function fromDay(day: string): Date {
  const [y, m, d] = day.split("-").map(Number);
  return new Date(y, m - 1, d);
}

export function toDay(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}
