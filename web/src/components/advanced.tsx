import { ChevronRight } from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";

// Advanced folds a form's rarely changed fields under one line, so that a
// form asks first for what most people fill in. It opens by itself when
// a field in it is invalid, so that an error is never hidden.
export function Advanced({ children, invalid, summary }: { children: ReactNode; invalid?: boolean; summary?: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const shown = open || !!invalid;
  return (
    <div className="flex flex-col gap-5 border-t pt-4">
      <button type="button" aria-expanded={shown} onClick={() => setOpen(!shown)} className="flex items-center gap-1.5 self-start rounded-md text-sm font-medium text-muted-foreground outline-ring hover:text-foreground focus-visible:outline-2">
        <ChevronRight className={`size-4 transition-transform ${shown ? "rotate-90" : ""}`} aria-hidden="true" />
        {t("common.advanced")}
        {summary && !shown && <span className="font-normal">· {summary}</span>}
      </button>
      <AnimatePresence initial={false}>
        {shown && (
          <motion.div initial={{ height: 0, opacity: 0 }} animate={{ height: "auto", opacity: 1 }} exit={{ height: 0, opacity: 0 }} transition={{ duration: 0.2 }} className="-m-1 overflow-hidden p-1">
            <div className="flex flex-col gap-5">{children}</div>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}
