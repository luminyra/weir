import { LogIn } from "lucide-react";
import { motion } from "motion/react";
import { useState } from "react";

import { useT } from "../lib/lang";
import { Button, ErrorNote, Field, Input, Logo, Switch } from "../ui/kit";

export function Login({ error, onSubmit }: { error?: string; onSubmit: (token: string, remember: boolean) => void }) {
  const t = useT();
  const [token, setToken] = useState("");
  const [remember, setRemember] = useState(false);
  return (
    <div className="grid min-h-screen lg:grid-cols-[1.1fr_1fr]">
      <aside className="relative hidden overflow-hidden bg-[#f6ead7] lg:block" aria-hidden="true">
        <motion.img
          src={`${import.meta.env.BASE_URL}cover.webp`}
          alt=""
          className="absolute inset-0 size-full object-cover"
          initial={{ opacity: 0, scale: 1.04 }}
          animate={{ opacity: 1, scale: 1 }}
          transition={{ duration: 0.9, ease: [0.22, 1, 0.36, 1] }}
        />
        <div className="absolute inset-x-0 bottom-0 bg-gradient-to-t from-[#3b2a1a]/55 to-transparent p-10 pt-24 text-white">
          <p className="text-heading-24">weir</p>
          <p className="mt-1 max-w-sm text-copy-14 text-white/85">
            {t("One endpoint for every model your team uses, with routes, budgets and a record of each request.", "团队用到的所有模型，一个入口：路由、预算，每个请求都有记录。")}
          </p>
        </div>
      </aside>
      <div className="relative flex items-center justify-center px-4 py-10">
      <motion.form
        initial={{ opacity: 0, y: 8 }}
        animate={{ opacity: 1, y: 0 }}
        transition={{ duration: 0.24 }}
        className="relative flex w-full max-w-sm flex-col gap-5"
        onSubmit={(e) => {
          e.preventDefault();
          if (token.trim()) onSubmit(token.trim(), remember);
        }}
      >
        <div className="flex flex-col items-start gap-4">
          <Logo className="size-12" />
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
    </div>
  );
}
