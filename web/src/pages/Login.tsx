import { LogIn } from "lucide-react";
import { motion } from "motion/react";
import { useState } from "react";

import { useT } from "../lib/lang";
import { Button, ErrorNote, Field, Input, Switch } from "../ui/kit";

export function Login({ error, onSubmit }: { error?: string; onSubmit: (token: string, remember: boolean) => void }) {
  const t = useT();
  const [token, setToken] = useState("");
  const [remember, setRemember] = useState(false);
  return (
    <div className="relative flex min-h-screen items-center justify-center overflow-hidden px-4">
      <div className="pointer-events-none absolute -top-40 left-1/2 size-[36rem] -translate-x-1/2 rounded-full bg-accent-200 opacity-60 blur-3xl" aria-hidden="true" />
      <motion.form
        initial={{ opacity: 0, y: 8, scale: 0.98 }}
        animate={{ opacity: 1, y: 0, scale: 1 }}
        transition={{ duration: 0.24 }}
        className="material-medium relative flex w-full max-w-sm flex-col gap-5 bg-surface p-7"
        onSubmit={(e) => {
          e.preventDefault();
          if (token.trim()) onSubmit(token.trim(), remember);
        }}
      >
        <div className="flex flex-col items-start gap-3">
          <svg viewBox="0 0 32 32" className="size-10" aria-hidden="true">
            <rect width="32" height="32" rx="8" className="fill-accent" />
            <path d="M6 12h20M6 12c3 0 3 8 6 8s3-8 6-8 3 8 6 8" className="stroke-on-accent" strokeWidth="2.5" fill="none" strokeLinecap="round" />
          </svg>
          <div>
            <h1 className="text-heading-24">{t("Sign in to weir", "登录 weir")}</h1>
            <p className="mt-1 text-copy-14 text-muted">
              {t("Use a weir key or a ward access token. Admin keys see the whole gateway; other keys see their own usage.", "使用 weir 密钥或 ward 访问令牌。管理员密钥可管理整个网关，其他密钥只能查看自己的用量。")}
            </p>
          </div>
        </div>
        <Field label={t("Key or token", "密钥或令牌")}>
          <Input type="password" autoComplete="current-password" autoFocus value={token} onChange={(e) => setToken(e.target.value)} placeholder="weir_…" />
        </Field>
        <Switch label={t("Remember on this device", "在此设备上记住")} checked={remember} onCheckedChange={setRemember} />
        <ErrorNote error={error} />
        <Button tone="primary" type="submit" icon={LogIn} disabled={!token.trim()}>
          {t("Sign in", "登录")}
        </Button>
      </motion.form>
    </div>
  );
}
