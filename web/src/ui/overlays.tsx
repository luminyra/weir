import { AlertDialog } from "@base-ui/react/alert-dialog";
import { Dialog } from "@base-ui/react/dialog";
import { Toast } from "@base-ui/react/toast";
import { Tooltip } from "@base-ui/react/tooltip";
import { Check, CircleAlert, Copy, TriangleAlert, X } from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import { type ReactNode, useEffect, useState } from "react";

import { relative, time, when } from "../lib/format";
import { useT } from "../lib/lang";
import { Button, ErrorNote, IconButton, focus } from "./display";
import { backdrop as fade, dialog, enter, leave, popup } from "./motion";

const backdrop = "fixed inset-0 z-40 bg-black/40 backdrop-blur-[2px]";
const viewport = "fixed inset-0 z-40 flex items-center justify-center p-4";

export function Modal({ title, open, onClose, children, footer, wide }: { title: string; open: boolean; onClose: () => void; children: ReactNode; footer?: ReactNode; wide?: boolean }) {
  const t = useT();
  return (
    <Dialog.Root open={open} onOpenChange={(o) => !o && onClose()}>
      <AnimatePresence>
        {open && (
      <Dialog.Portal keepMounted>
        <Dialog.Backdrop className={backdrop} render={fade} />
        <Dialog.Viewport className={viewport}>
          <Dialog.Popup render={dialog} className={`material-modal flex max-h-[85vh] w-full flex-col bg-surface text-ink outline-none ${wide ? "max-w-3xl" : "max-w-lg"}`}>
            <div className="flex items-center justify-between gap-3 border-b border-line py-3 pr-3 pl-5">
              <Dialog.Title className="text-heading-20">{title}</Dialog.Title>
              <Dialog.Close render={<IconButton icon={X} label={t("Close", "关闭")} small />} />
            </div>
            <div className="flex flex-col gap-4 overflow-y-auto px-5 py-4">{children}</div>
            {footer && <div className="flex justify-end gap-2 border-t border-line px-5 py-3">{footer}</div>}
          </Dialog.Popup>
        </Dialog.Viewport>
      </Dialog.Portal>
        )}
      </AnimatePresence>
    </Dialog.Root>
  );
}

// A form in a modal: submit runs the action, shows its error and closes on
// success with a short confirmation.
export function FormModal({
  title,
  open,
  onClose,
  onSubmit,
  submit,
  children,
  wide,
  danger,
  done,
}: {
  title: string;
  open: boolean;
  onClose: () => void;
  onSubmit: () => Promise<unknown>;
  submit?: string;
  children: ReactNode;
  wide?: boolean;
  danger?: boolean;
  // done is the confirmation shown after a successful submit; "" shows none.
  done?: string;
}) {
  const t = useT();
  const toast = useToast();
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
      const note = done ?? t("Saved", "已保存");
      if (note) toast.success(note);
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
          <Button tone={danger ? "danger" : "primary"} busy={busy} onClick={() => run()}>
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

// Confirm asks before an action that cannot be undone.
export function Confirm({ text, onConfirm, label, children }: { text: string; onConfirm: () => Promise<unknown>; label?: string; children: (open: () => void) => ReactNode }) {
  const t = useT();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<Error | null>(null);
  return (
    <>
      {children(() => {
        setError(null);
        setOpen(true);
      })}
      <AlertDialog.Root open={open} onOpenChange={setOpen}>
        <AnimatePresence>
          {open && (
        <AlertDialog.Portal keepMounted>
          <AlertDialog.Backdrop className={backdrop} render={fade} />
          <AlertDialog.Viewport className={viewport}>
            <AlertDialog.Popup render={dialog} className="material-modal flex w-full max-w-md flex-col gap-4 bg-surface p-5 text-ink outline-none">
              <div className="flex gap-3">
                <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-danger/12 text-danger">
                  <TriangleAlert size={18} aria-hidden="true" />
                </span>
                <div className="flex flex-col gap-1">
                  <AlertDialog.Title className="text-heading-20">{t("Are you sure?", "确认操作？")}</AlertDialog.Title>
                  <AlertDialog.Description className="text-copy-14 text-muted">{text}</AlertDialog.Description>
                </div>
              </div>
              <ErrorNote error={error} />
              <div className="flex justify-end gap-2">
                <AlertDialog.Close render={<Button tone="ghost">{t("Cancel", "取消")}</Button>} />
                <Button
                  tone="danger"
                  busy={busy}
                  onClick={async () => {
                    setBusy(true);
                    setError(null);
                    try {
                      await onConfirm();
                      setOpen(false);
                      toast.success(t("Done", "已完成"));
                    } catch (err) {
                      setError(err as Error);
                    } finally {
                      setBusy(false);
                    }
                  }}
                >
                  {label ?? t("Delete", "删除")}
                </Button>
              </div>
            </AlertDialog.Popup>
          </AlertDialog.Viewport>
        </AlertDialog.Portal>
          )}
        </AnimatePresence>
      </AlertDialog.Root>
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
        <code className="flex-1 overflow-x-auto rounded-sm bg-sunk px-3 py-2 font-mono text-[13px] whitespace-nowrap shadow-base">{value}</code>
        <CopyButton value={value ?? ""} />
      </div>
    </Modal>
  );
}

export function CopyButton({ value }: { value: string }) {
  const t = useT();
  const toast = useToast();
  const [done, setDone] = useState(false);
  return (
    <Button
      small
      icon={done ? Check : Copy}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(value);
          setDone(true);
          toast.success(t("Copied to the clipboard", "已复制到剪贴板"));
          setTimeout(() => setDone(false), 1500);
        } catch {
          toast.error(t("The browser did not allow copying.", "浏览器不允许复制。"));
        }
      }}
    >
      {done ? t("Copied", "已复制") : t("Copy", "复制")}
    </Button>
  );
}

// Tip shows a short note on hover or keyboard focus, in place of the
// browser's title attribute.
export function Tip({ content, children }: { content: ReactNode; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  if (!content) return <>{children}</>;
  return (
    <Tooltip.Root open={open} onOpenChange={setOpen}>
      <Tooltip.Trigger render={<span tabIndex={0} className={`cursor-help rounded-[3px] ${focus}`} />}>{children}</Tooltip.Trigger>
      <AnimatePresence>
        {open && (
          <Tooltip.Portal keepMounted>
            <Tooltip.Positioner sideOffset={6} className="z-60">
              <Tooltip.Popup render={popup} className="origin-(--transform-origin) max-w-sm rounded-sm bg-neutral-1000 px-2.5 py-1.5 text-label-12 break-words whitespace-pre-wrap text-neutral-100 shadow-medium">{content}</Tooltip.Popup>
            </Tooltip.Positioner>
          </Tooltip.Portal>
        )}
      </AnimatePresence>
    </Tooltip.Root>
  );
}

export function TipProvider({ children }: { children: ReactNode }) {
  return <Tooltip.Provider delay={300}>{children}</Tooltip.Provider>;
}

type Tone = "success" | "error";

// useToast posts a short note to the corner of the screen.
export function useToast() {
  const manager = Toast.useToastManager();
  return {
    success: (title: string) => manager.add({ title, type: "success", timeout: 2500 }),
    error: (title: string) => manager.add({ title, type: "error", timeout: 5000 }),
  };
}

export function Toaster({ children }: { children: ReactNode }) {
  return (
    <Toast.Provider limit={3}>
      {children}
      <Toast.Portal>
        <Toast.Viewport className="fixed right-4 bottom-4 z-70 flex w-[min(22rem,calc(100vw-2rem))] flex-col gap-2">
          <Toasts />
        </Toast.Viewport>
      </Toast.Portal>
    </Toast.Provider>
  );
}

function Toasts() {
  const t = useT();
  const { toasts } = Toast.useToastManager();
  return toasts.map((toast) => {
    const tone = (toast.type as Tone | undefined) ?? "success";
    const Icon = tone === "error" ? CircleAlert : Check;
    return (
      <Toast.Root
        key={toast.id}
        toast={toast}
        className="material-menu w-full bg-surface"
        render={
          <motion.div
            layout
            initial={{ opacity: 0, y: 16 }}
            animate={toast.transitionStatus === "ending" || toast.limited ? { opacity: 0, x: 48, transition: leave } : { opacity: 1, x: 0, y: 0, transition: enter }}
          />
        }
      >
        <Toast.Content className="flex items-center gap-2.5 px-3.5 py-3">
          <span className={`flex size-5 shrink-0 items-center justify-center rounded-full ${tone === "error" ? "bg-danger/12 text-danger" : "bg-success/12 text-success"}`}>
            <Icon size={13} strokeWidth={2.5} aria-hidden="true" />
          </span>
          <Toast.Title className="min-w-0 flex-1 text-label-14" />
          <Toast.Close aria-label={t("Dismiss", "关闭")} className="flex size-6 cursor-pointer items-center justify-center rounded-[5px] text-muted hover:bg-neutral-200 hover:text-ink">
            <X size={13} aria-hidden="true" />
          </Toast.Close>
        </Toast.Content>
      </Toast.Root>
    );
  });
}

// When shows a moment briefly, how long ago or the time, with the full
// date and time on hover.
export function When({ value, ago }: { value?: string; ago?: boolean }) {
  if (!value) return <span className="text-muted">—</span>;
  return (
    <Tip content={time(value)}>
      <span className="whitespace-nowrap text-muted tabular-nums">{ago ? relative(value) : when(value)}</span>
    </Tip>
  );
}
