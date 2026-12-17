import { useTranslation } from "react-i18next";

import { CopyButton } from "@/components/copy-button";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";

// SecretDialog shows a secret once, such as a new API key.
export function SecretDialog({ value, onClose }: { value: string | null; onClose: () => void }) {
  const { t } = useTranslation();
  return (
    <Dialog open={value !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("secret.title")}</DialogTitle>
          <DialogDescription>{t("secret.description")}</DialogDescription>
        </DialogHeader>
        <div className="flex gap-2">
          <code className="flex-1 overflow-x-auto rounded-md border bg-muted px-3 py-2 font-mono text-[13px] whitespace-nowrap">{value}</code>
          <CopyButton value={value ?? ""} />
        </div>
        <DialogFooter>
          <Button onClick={onClose}>{t("common.done")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
