import { useState } from "react";

import { type AccountQuota, api, enc } from "../lib/api";
import { relative, time } from "../lib/format";
import { useT } from "../lib/lang";
import { useLoad } from "../lib/use";
import { Badge, Button, Card, Confirm, ErrorNote, Field, FormModal, Input, Meter, Mono, PageHeader, TextArea } from "../ui/kit";

// Accounts manages a personal gateway: which signed-in subscription
// accounts serve requests, their allowances and the model aliases.
export function Accounts() {
  const t = useT();
  const accounts = useLoad(() => api.get<string[]>("/personal/accounts"), []);
  const quotas = useLoad(() => api.get<{ data: AccountQuota[] }>("/personal/quotas").then((r) => r.data), []);
  const models = useLoad(() => api.get<string[]>("/personal/models"), []);
  const [adding, setAdding] = useState(false);
  const [ref, setRef] = useState("");
  const [editingModels, setEditingModels] = useState(false);
  const [modelText, setModelText] = useState("");
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<Error | null>(null);

  const quotaOf = (a: string) => quotas.data?.find((q) => q.account === a);
  const byProvider = new Map<string, string[]>();
  for (const a of accounts.data ?? []) {
    const p = a.split(":")[0];
    byProvider.set(p, [...(byProvider.get(p) ?? []), a]);
  }

  return (
    <>
      <PageHeader
        title={t("Account pool", "账号池")}
        description={t(
          "Your own signed-in subscription accounts, served on loopback for your own tools. Sign in once with weir auth login provider:profile, then mount the account here.",
          "你自己已登录的订阅账号，只在本机回环地址上供自己的工具使用。先用 weir auth login provider:profile 登录一次，再在这里挂载。",
        )}
        actions={
          <>
            <Button
              disabled={refreshing}
              onClick={async () => {
                setRefreshing(true);
                setError(null);
                try {
                  await api.post("/personal/quotas");
                  quotas.reload();
                } catch (e) {
                  setError(e as Error);
                } finally {
                  setRefreshing(false);
                }
              }}
            >
              {refreshing ? t("Reading…", "读取中…") : t("Read allowances", "读取额度")}
            </Button>
            <Button tone="primary" onClick={() => setAdding(true)}>
              {t("Mount account", "挂载账号")}
            </Button>
          </>
        }
      />
      <ErrorNote error={accounts.error ?? quotas.error ?? error} />
      <div className="flex flex-col gap-4">
        {[...byProvider.entries()].map(([provider, list]) => (
          <Card key={provider} title={<span className="flex items-center gap-2">{provider} <Badge>{list.length}</Badge></span>}>
            {list.length > 1 && (
              <p className="border-b border-line px-4 py-2.5 text-copy-14 text-muted">
                {t("With several accounts, send X-Weir-Account: provider:profile to pin one, or X-Weir-Account: pool for quota-aware routing and failover.", "有多个账号时，请求头带 X-Weir-Account: provider:profile 可固定账号，带 X-Weir-Account: pool 则按额度路由并自动切换。")}
              </p>
            )}
            <ul className="divide-y divide-line">
              {list.map((a) => {
                const q = quotaOf(a);
                return (
                  <li key={a} className="flex flex-wrap items-center justify-between gap-4 px-4 py-3">
                    <div className="flex min-w-48 flex-col gap-1">
                      <Mono>{a}</Mono>
                      <span className="text-label-12 text-muted">
                        {q?.plan ? `${q.plan} · ` : ""}
                        {q?.read_at ? `${t("read", "读取于")} ${time(q.read_at)}` : t("not read yet", "尚未读取")}
                      </span>
                    </div>
                    <div className="flex flex-1 flex-wrap justify-end gap-4">
                      {q?.error && <span className="text-label-12 text-danger">{q.error}</span>}
                      {q?.unsupported && <span className="text-label-12 text-muted">{t("allowance not reported", "不支持读取额度")}</span>}
                      {(q?.windows ?? []).map((w) => (
                        <Meter
                          key={w.name + (w.model ?? "")}
                          used={w.used}
                          limit={w.limit || 100}
                          label={
                            <>
                              <span>
                                {w.name}
                                {w.model ? ` · ${w.model}` : ""}
                              </span>
                              <span>
                                {Math.round(w.used)}%{w.resets_at ? ` · ${relative(w.resets_at)}` : ""}
                              </span>
                            </>
                          }
                        />
                      ))}
                    </div>
                    <Confirm
                      label={t("Unmount", "卸载")}
                      text={t(`Unmount ${a}? Its login stays; requests in progress finish.`, `卸载 ${a}？登录状态会保留，进行中的请求会正常完成。`)}
                      onConfirm={async () => {
                        await api.del(`/personal/accounts/${enc(a)}`);
                        accounts.reload();
                        quotas.reload();
                      }}
                    >
                      {(o) => (
                        <Button small tone="danger" onClick={o}>
                          {t("Unmount", "卸载")}
                        </Button>
                      )}
                    </Confirm>
                  </li>
                );
              })}
            </ul>
          </Card>
        ))}
        {accounts.data?.length === 0 && (
          <Card>
            <p className="px-4 py-10 text-center text-copy-14 text-muted">{t("No accounts mounted: the models answer only after you mount one.", "没有挂载账号：挂载之后模型才能响应。")}</p>
          </Card>
        )}

        <Card
          title={t("Model aliases", "模型别名")}
          actions={
            <Button
              small
              onClick={() => {
                setModelText((models.data ?? []).join("\n"));
                setEditingModels(true);
              }}
            >
              {t("Edit", "编辑")}
            </Button>
          }
        >
          <ul className="divide-y divide-line">
            {(models.data ?? []).map((m) => {
              const [alias, target] = m.split("=");
              return (
                <li key={m} className="flex items-center gap-3 px-4 py-2.5">
                  <Mono>{alias}</Mono>
                  <span className="text-muted">→</span>
                  <Mono>{target}</Mono>
                </li>
              );
            })}
          </ul>
        </Card>
      </div>

      <FormModal
        title={t("Mount account", "挂载账号")}
        open={adding}
        onClose={() => setAdding(false)}
        submit={t("Mount", "挂载")}
        onSubmit={async () => {
          await api.put(`/personal/accounts/${enc(ref.trim())}`, {});
          setRef("");
          accounts.reload();
          quotas.reload();
        }}
      >
        <Field label={t("Account", "账号")} hint={t("provider:profile, such as codex:work. Sign in first: weir auth login codex:work", "格式为 provider:profile，例如 codex:work。需先登录：weir auth login codex:work")}>
          <Input value={ref} required onChange={(e) => setRef(e.target.value)} placeholder="codex:work" />
        </Field>
      </FormModal>
      <FormModal
        title={t("Model aliases", "模型别名")}
        open={editingModels}
        onClose={() => setEditingModels(false)}
        onSubmit={async () => {
          const list = modelText.split("\n").map((s) => s.trim()).filter(Boolean);
          await api.put("/personal/models", list);
          models.reload();
        }}
      >
        <p className="text-copy-14 text-muted">{t("One alias=provider/model per line, such as fast=claude/haiku. The list replaces the current one.", "每行一个 alias=provider/model，例如 fast=claude/haiku。保存后整体替换当前列表。")}</p>
        <TextArea spellCheck={false} value={modelText} onChange={(e) => setModelText(e.target.value)} />
      </FormModal>
    </>
  );
}
