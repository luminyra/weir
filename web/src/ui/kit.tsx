import { type ReactNode, useEffect, useId, useRef, useState } from "react";

import { useT } from "../lib/lang";

const focus = "outline-focus focus-visible:outline-2 focus-visible:outline-offset-2";

type ButtonProps = React.ButtonHTMLAttributes<HTMLButtonElement> & {
  tone?: "primary" | "plain" | "danger" | "ghost";
  small?: boolean;
};

export function Button({ tone = "plain", small, className = "", ...rest }: ButtonProps) {
  const tones = {
    primary: "bg-accent text-on-accent hover:bg-accent-hover",
    plain: "bg-surface text-ink shadow-base hover:bg-neutral-200",
    danger: "bg-surface text-danger shadow-base hover:bg-danger/10",
    ghost: "text-muted hover:bg-neutral-200 hover:text-ink",
  };
  const size = small ? "h-7 px-2.5 text-label-12" : "h-9 px-3.5 text-label-14";
  return (
    <button
      type="button"
      className={`${tones[tone]} ${size} ${focus} inline-flex items-center justify-center gap-1.5 rounded-sm whitespace-nowrap transition-colors disabled:pointer-events-none disabled:opacity-50 ${className}`}
      {...rest}
    />
  );
}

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
const control = `w-full rounded-sm bg-sunk px-3 text-ink shadow-base placeholder:text-muted ${focus}`;

export function Input({ compact, ...props }: React.InputHTMLAttributes<HTMLInputElement> & { compact?: boolean }) {
  return <input {...props} className={`${control} ${compact ? "h-7 text-label-12" : "h-9 text-copy-14"}`} />;
}

export function TextArea({ tall, ...props }: React.TextareaHTMLAttributes<HTMLTextAreaElement> & { tall?: boolean }) {
  return (
    <textarea
      {...props}
      className={`w-full rounded-sm bg-sunk p-3 font-mono text-[13px] leading-5 text-ink shadow-base ${focus} ${tall ? "min-h-80" : "min-h-28"}`}
    />
  );
}

export function Select({
  options,
  ...props
}: React.SelectHTMLAttributes<HTMLSelectElement> & { options: (string | [string, string])[] }) {
  return (
    <select {...props} className={`${control} h-9 pr-8 text-copy-14`}>
      {options.map((o) => {
        const [value, label] = typeof o === "string" ? [o, o] : o;
        return (
          <option key={value} value={value}>
            {label}
          </option>
        );
      })}
    </select>
  );
}

export function Check({ label, ...props }: React.InputHTMLAttributes<HTMLInputElement> & { label: string }) {
  return (
    <label className="inline-flex items-center gap-2 text-label-14">
      <input type="checkbox" className={`size-4 accent-accent ${focus}`} {...props} />
      {label}
    </label>
  );
}

export function Card({ title, actions, children, className = "" }: { title?: ReactNode; actions?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <section className={`material-small bg-surface ${className}`}>
      {(title || actions) && (
        <header className="flex items-center justify-between gap-3 border-b border-line px-4 py-3">
          <h2 className="text-label-14">{title}</h2>
          <div className="flex items-center gap-2">{actions}</div>
        </header>
      )}
      {children}
    </section>
  );
}

export function Badge({ tone = "neutral", children }: { tone?: "neutral" | "success" | "danger" | "warning" | "accent"; children: ReactNode }) {
  const tones = {
    neutral: "bg-neutral-200 text-neutral-900",
    success: "bg-success/12 text-success",
    danger: "bg-danger/12 text-danger",
    warning: "bg-warning/15 text-warning",
    accent: "bg-accent-200 text-accent-ink",
  };
  return <span className={`${tones[tone]} inline-flex h-5 items-center rounded-full px-2 text-label-12 whitespace-nowrap`}>{children}</span>;
}

export interface Column<T> {
  head: ReactNode;
  cell: (row: T) => ReactNode;
  align?: "right";
  className?: string;
}

export function Table<T>({ rows, columns, rowKey, empty }: { rows: T[]; columns: Column<T>[]; rowKey: (row: T) => string; empty?: ReactNode }) {
  const t = useT();
  if (rows.length === 0) return <Empty>{empty ?? t("Nothing here yet.", "暂无数据。")}</Empty>;
  return (
    <div className="overflow-x-auto">
      <table className="w-full border-collapse text-copy-14">
        <thead>
          <tr className="border-b border-line text-left">
            {columns.map((c, i) => (
              <th key={i} className={`px-4 py-2.5 text-label-12 font-medium whitespace-nowrap text-muted ${c.align === "right" ? "text-right" : ""}`}>
                {c.head}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={rowKey(r)} className="border-b border-line last:border-0 hover:bg-neutral-100">
              {columns.map((c, i) => (
                <td key={i} className={`px-4 py-2.5 align-middle ${c.align === "right" ? "text-right tabular-nums" : ""} ${c.className ?? ""}`}>
                  {c.cell(r)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <p className="px-4 py-10 text-center text-copy-14 text-muted">{children}</p>;
}

export function ConcurrencyLimit({ value = 0, save }: { value?: number; save: (limit: number) => Promise<void> }) {
  const t = useT();
  const [error, setError] = useState<Error | null>(null);
  const [pending, setPending] = useState(false);

  return (
    <div>
      <Input
        key={value}
        compact
        type="number"
        min={0}
        max={2147483647}
        aria-label={t("Concurrency limit", "并发上限")}
        defaultValue={value}
        disabled={pending}
        onBlur={async (e) => {
          const field = e.currentTarget;
          const limit = field.valueAsNumber;
          if (!field.checkValidity() || !Number.isInteger(limit) || limit === value) {
            field.value = String(value);
            return;
          }
          setError(null);
          setPending(true);
          try {
            await save(limit);
          } catch (cause) {
            setError(cause instanceof Error ? cause : new Error(String(cause)));
            field.value = String(value);
          } finally {
            setPending(false);
          }
        }}
      />
      <ErrorNote error={error} />
    </div>
  );
}

export function ErrorNote({ error }: { error?: Error | string | null }) {
  if (!error) return null;
  const text = typeof error === "string" ? error : error.message;
  return <p className="rounded-sm bg-danger/10 px-3 py-2 text-copy-14 text-danger">{text}</p>;
}

export function PageHeader({ title, description, actions }: { title: string; description?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="mb-6 flex flex-wrap items-end justify-between gap-4">
      <div>
        <h1 className="text-heading-24">{title}</h1>
        {description && <p className="mt-1 max-w-2xl text-copy-14 text-muted">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

export function Modal({ title, open, onClose, children, footer, wide }: { title: string; open: boolean; onClose: () => void; children: ReactNode; footer?: ReactNode; wide?: boolean }) {
  const ref = useRef<HTMLDialogElement>(null);
  const id = useId();
  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (open && !d.open) d.showModal();
    if (!open && d.open) d.close();
  }, [open]);
  return (
    <dialog
      ref={ref}
      aria-labelledby={id}
      onClose={onClose}
      onCancel={onClose}
      className={`material-modal m-auto w-[calc(100%-2rem)] bg-surface p-0 text-ink backdrop:bg-black/40 ${wide ? "max-w-3xl" : "max-w-lg"}`}
    >
      {open && (
        <div className="flex max-h-[85vh] flex-col">
          <h2 id={id} className="border-b border-line px-5 py-4 text-heading-20">
            {title}
          </h2>
          <div className="flex flex-col gap-4 overflow-y-auto px-5 py-4">{children}</div>
          {footer && <div className="flex justify-end gap-2 border-t border-line px-5 py-3">{footer}</div>}
        </div>
      )}
    </dialog>
  );
}

// A form in a modal: submit runs the action, shows its error and closes on
// success.
export function FormModal({
  title,
  open,
  onClose,
  onSubmit,
  submit,
  children,
  wide,
  danger,
}: {
  title: string;
  open: boolean;
  onClose: () => void;
  onSubmit: () => Promise<unknown>;
  submit?: string;
  children: ReactNode;
  wide?: boolean;
  danger?: boolean;
}) {
  const t = useT();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<Error | null>(null);
  useEffect(() => {
    if (open) setError(null);
  }, [open]);
  const run = async (e?: React.FormEvent) => {
    e?.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await onSubmit();
      onClose();
    } catch (err) {
      setError(err as Error);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      title={title}
      open={open}
      onClose={onClose}
      wide={wide}
      footer={
        <>
          <Button tone="ghost" onClick={onClose}>
            {t("Cancel", "取消")}
          </Button>
          <Button tone={danger ? "danger" : "primary"} disabled={busy} onClick={() => run()}>
            {submit ?? t("Save", "保存")}
          </Button>
        </>
      }
    >
      <form onSubmit={run} className="flex flex-col gap-4">
        {children}
        <button type="submit" hidden />
      </form>
      <ErrorNote error={error} />
    </Modal>
  );
}

export function Confirm({ text, onConfirm, label, children }: { text: string; onConfirm: () => Promise<unknown>; label?: string; children: (open: () => void) => ReactNode }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  return (
    <>
      {children(() => setOpen(true))}
      <FormModal title={t("Are you sure?", "确认操作？")} open={open} onClose={() => setOpen(false)} onSubmit={onConfirm} submit={label ?? t("Delete", "删除")} danger>
        <p className="text-copy-14">{text}</p>
      </FormModal>
    </>
  );
}

// A secret shown once, such as a new API key.
export function SecretOnce({ value, onClose }: { value: string | null; onClose: () => void }) {
  const t = useT();
  return (
    <Modal title={t("Copy it now", "请立即复制")} open={value !== null} onClose={onClose} footer={<Button onClick={onClose}>{t("Done", "完成")}</Button>}>
      <p className="text-copy-14 text-muted">{t("weir shows this key only once. It stores only a hash.", "weir 只显示一次这个密钥，数据库里只保存哈希。")}</p>
      <div className="flex gap-2">
        <code className="flex-1 overflow-x-auto rounded-sm bg-sunk px-3 py-2 font-mono text-[13px] whitespace-nowrap">{value}</code>
        <CopyButton value={value ?? ""} />
      </div>
    </Modal>
  );
}

export function CopyButton({ value }: { value: string }) {
  const t = useT();
  const [done, setDone] = useState(false);
  return (
    <Button
      small
      onClick={async () => {
        await navigator.clipboard.writeText(value);
        setDone(true);
        setTimeout(() => setDone(false), 1500);
      }}
    >
      {done ? t("Copied", "已复制") : t("Copy", "复制")}
    </Button>
  );
}

// Meter shows how much of a limit is used, coloured as it fills.
export function Meter({ used, limit, label }: { used: number; limit: number; label?: ReactNode }) {
  const pct = limit > 0 ? Math.min(100, (used / limit) * 100) : 0;
  const tone = pct >= 90 ? "bg-danger" : pct >= 70 ? "bg-warning" : "bg-accent";
  return (
    <div className="flex min-w-40 flex-col gap-1">
      {label && <div className="flex justify-between text-label-12 text-muted">{label}</div>}
      <div className="h-1.5 overflow-hidden rounded-full bg-neutral-300" role="meter" aria-valuenow={Math.round(pct)} aria-valuemin={0} aria-valuemax={100}>
        <div className={`h-full rounded-full ${tone}`} style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

export function Stat({ label, value, sub }: { label: string; value: ReactNode; sub?: ReactNode }) {
  return (
    <div className="material-small flex flex-col gap-1 bg-surface px-4 py-3.5">
      <span className="text-label-12 text-muted">{label}</span>
      <span className="text-heading-24 tabular-nums">{value}</span>
      {sub && <span className="text-label-12 text-muted">{sub}</span>}
    </div>
  );
}

export function Tabs<K extends string>({ value, onChange, items }: { value: K; onChange: (k: K) => void; items: [K, string][] }) {
  return (
    <div role="tablist" className="inline-flex gap-1 rounded-sm bg-neutral-200 p-1">
      {items.map(([k, label]) => (
        <button
          key={k}
          role="tab"
          aria-selected={value === k}
          onClick={() => onChange(k)}
          className={`${focus} h-7 rounded-[6px] px-3 text-label-12 transition-colors ${value === k ? "bg-surface text-ink shadow-base" : "text-muted hover:text-ink"}`}
        >
          {label}
        </button>
      ))}
    </div>
  );
}

export function Mono({ children }: { children: ReactNode }) {
  return <code className="font-mono text-[13px] text-ink">{children}</code>;
}

// JSON editing for the members of a resource that the forms do not cover.
export function useJSON(initial: unknown) {
  const [text, setText] = useState(() => JSON.stringify(initial, null, 2));
  const parse = (): unknown => {
    try {
      return JSON.parse(text);
    } catch (e) {
      throw new Error("JSON: " + (e as Error).message);
    }
  };
  return { text, setText, parse, reset: (v: unknown) => setText(JSON.stringify(v, null, 2)) };
}
