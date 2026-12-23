import { CopyButton } from "@luminyra/console/copy-button";
import { Segmented } from "@luminyra/console/segmented";
import { Button } from "@luminyra/console/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@luminyra/console/ui/dialog";
import { TriangleAlert } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { useSession } from "@/context/session";

type Client = "claude" | "openai" | "curl";

// snippet is how a client is pointed at weir with a key.
function snippet(client: Client, base: string, key: string): string {
  switch (client) {
    case "claude":
      return `export ANTHROPIC_BASE_URL=${base}\nexport ANTHROPIC_AUTH_TOKEN=${key}`;
    case "openai":
      return `export OPENAI_BASE_URL=${base}/v1\nexport OPENAI_API_KEY=${key}`;
    case "curl":
      return `curl ${base}/v1/chat/completions \\\n  -H "Authorization: Bearer ${key}" \\\n  -d '{"model":"<route>","messages":[{"role":"user","content":"Hello"}]}'`;
  }
}

// SecretDialog shows a new key once, with what a person does next: the
// gateway's address and how to point Claude Code, an OpenAI SDK or curl
// at it.
export function SecretDialog({ value, onClose }: { value: string | null; onClose: () => void }) {
  const { t } = useTranslation();
  const { config } = useSession();
  const [client, setClient] = useState<Client>("claude");
  // weir serves the model APIs where it serves the admin API: the
  // console's own address when one host serves both, with any path the
  // server is under, such as https://example.com/gw.
  const base = config.server.replace(/\/+$/, "");
  const key = value ?? "";
  return (
    <Dialog open={value !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-xl *:min-w-0">
        <DialogHeader>
          <DialogTitle>{t("secret.created")}</DialogTitle>
          <DialogDescription>{t("secret.description")}</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-2">
          <div className="flex items-center gap-2">
            <code className="flex-1 overflow-x-auto rounded-lg border bg-muted px-3 py-2.5 font-mono text-[13px] whitespace-nowrap">{key}</code>
            <CopyButton value={key} />
          </div>
          <p className="flex items-center gap-1.5 text-xs text-warning">
            <TriangleAlert className="size-3.5" aria-hidden="true" />
            {t("secret.once")}
          </p>
        </div>
        <div className="flex flex-col gap-3 border-t pt-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-sm font-medium">{t("secret.use")}</span>
            <Segmented
              label={t("secret.use")}
              value={client}
              onChange={setClient}
              items={[
                { value: "claude", label: "Claude Code" },
                { value: "openai", label: "OpenAI SDK" },
                { value: "curl", label: "curl" },
              ]}
            />
          </div>
          <div className="relative">
            <pre className="overflow-x-auto rounded-lg bg-[#101828] p-4 pt-12 font-mono text-[12.5px] leading-relaxed whitespace-pre-wrap break-all text-[#e4e7ec]">{snippet(client, base, key)}</pre>
            <div className="absolute top-2.5 right-2.5">
              <CopyButton value={snippet(client, base, key)} />
            </div>
          </div>
        </div>
        <DialogFooter>
          <Button onClick={onClose}>{t("secret.saved")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
