import { Ellipsis, Pencil } from "lucide-react";
import { type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";

export interface RowAction {
  label: string;
  icon: ReactNode;
  onSelect: () => unknown;
  disabled?: boolean;
}

// RowMenu is a table row's actions in one narrow column, the same on every
// page: an edit button, then the rest in a menu, the destructive one last
// and confirmed first.
export function RowMenu({ name, onEdit, actions = [], danger, size = "sm" }: { name: string; onEdit?: () => void; actions?: RowAction[]; danger?: RowAction & { confirm: string; confirmLabel?: string }; size?: "sm" | "default" }) {
  const { t } = useTranslation();
  const [confirming, setConfirming] = useState(false);
  return (
    <div className="flex items-center justify-end gap-1">
      {onEdit && (
        <Button size="icon-sm" variant="ghost" aria-label={`${t("common.edit")} ${name}`} title={t("common.edit")} onClick={onEdit}>
          <Pencil />
        </Button>
      )}
      {(actions.length > 0 || danger) && (
        <DropdownMenu>
          <DropdownMenuTrigger render={<Button size={size === "sm" ? "icon-sm" : "icon"} variant={size === "sm" ? "ghost" : "outline"} aria-label={t("members.actions", { name })} />}>
            <Ellipsis />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-auto min-w-44">
            {actions.map((a) => (
              <DropdownMenuItem key={a.label} disabled={a.disabled} onClick={() => void a.onSelect()}>
                {a.icon}
                {a.label}
              </DropdownMenuItem>
            ))}
            {danger && actions.length > 0 && <DropdownMenuSeparator />}
            {danger && (
              <DropdownMenuItem variant="destructive" disabled={danger.disabled} onClick={() => setConfirming(true)}>
                {danger.icon}
                {danger.label}
              </DropdownMenuItem>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
      {danger && <ConfirmDialog open={confirming} onOpenChange={setConfirming} description={danger.confirm} confirmLabel={danger.confirmLabel} onConfirm={async () => danger.onSelect()} />}
    </div>
  );
}
