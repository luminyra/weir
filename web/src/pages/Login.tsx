import { useState } from "react";

import { useT } from "../lib/lang";
import { Button, Check, ErrorNote, Field, Input } from "../ui/kit";

export function Login({ error, onSubmit }: { error?: string; onSubmit: (token: string, remember: boolean) => void }) {
  const t = useT();
  const [token, setToken] = useState("");
  const [remember, setRemember] = useState(false);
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
            {t("Sign in with a weir key or a ward access token. Admin keys see the whole gateway; other keys see their own usage.", "用 weir 密钥或 ward 访问令牌登录。管理员密钥可管理整个网关，其他密钥只能查看自己的用量。")}
          </p>
        </div>
        <Field label={t("Key or token", "密钥或令牌")}>
          <Input type="password" autoComplete="current-password" autoFocus value={token} onChange={(e) => setToken(e.target.value)} placeholder="weir_…" />
        </Field>
        <Check label={t("Remember on this device", "在此设备上记住")} checked={remember} onChange={(e) => setRemember(e.target.checked)} />
        <ErrorNote error={error} />
        <Button tone="primary" type="submit" disabled={!token.trim()}>
          {t("Sign in", "登录")}
        </Button>
      </form>
    </div>
  );
}
