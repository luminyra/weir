import { useState } from "react";

import type { ConsoleConfig } from "../lib/api";
import { useT } from "../lib/lang";
import { Button, Check, ErrorNote, Field, Input } from "../ui/kit";

export function Login({ config, error, onSubmit }: { config: ConsoleConfig; error?: string; onSubmit: (token: string, remember: boolean) => void }) {
  const t = useT();
  const [token, setToken] = useState("");
  const [remember, setRemember] = useState(false);
  const personal = config.mode === "personal";
  return (
    <div className="flex min-h-screen items-center justify-center px-4">
      <form
        className="material-medium flex w-full max-w-sm flex-col gap-5 bg-surface p-6"
        onSubmit={(e) => {
          e.preventDefault();
          if (token.trim()) onSubmit(token.trim(), remember);
        }}
      >
        <div>
          <h1 className="text-heading-24">weir</h1>
          <p className="mt-1 text-copy-14 text-muted">
            {personal
              ? t("Open the console link that weir personal printed, or paste the control key from ~/.weir/control-<port>.key.", "打开 weir personal 启动时输出的控制台链接，或粘贴 ~/.weir/control-<端口>.key 里的控制密钥。")
              : t("Sign in with a weir key or a ward access token. Admin keys see the whole gateway; other keys see their own usage.", "用 weir 密钥或 ward 访问令牌登录。管理员密钥可管理整个网关，其他密钥只能查看自己的用量。")}
          </p>
        </div>
        <Field label={personal ? t("Control key", "控制密钥") : t("Key or token", "密钥或令牌")}>
          <Input type="password" autoComplete="current-password" autoFocus value={token} onChange={(e) => setToken(e.target.value)} placeholder={personal ? "" : "weir_…"} />
        </Field>
        {!personal && <Check label={t("Remember on this device", "在此设备上记住")} checked={remember} onChange={(e) => setRemember(e.target.checked)} />}
        <ErrorNote error={error} />
        <Button tone="primary" type="submit" disabled={!token.trim()}>
          {t("Sign in", "登录")}
        </Button>
      </form>
    </div>
  );
}
