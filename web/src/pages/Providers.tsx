import { Ban, FlaskConical, KeyRound, Pencil, Plus, Power, RefreshCw, Trash2 } from "lucide-react";
import { useState } from "react";

import { api, type Credential, enc, type Preset, type Provider, type Quota } from "../lib/api";
import { relative, time } from "../lib/format";
import { useT } from "../lib/lang";
import { go } from "../lib/router";
import { listAll, useLoad } from "../lib/use";
import { BackLink, Badge, Button, Card, Combo, type Column, Confirm, ErrorNote, Field, FormModal, InlineNumber, Input, Meter, Mono, NumberInput, PageHeader, Select, Table, TextArea, useJSON } from "../ui/kit";

export function Providers({ route }: { route: string }) {
  const name = route.split("/")[1];
  return name ? <ProviderDetail name={decodeURIComponent(name)} /> : <ProviderList />;
}

function ProviderList() {
  const t = useT();
  const list = useLoad(() => listAll<Provider>("/weir/v1/admin/providers", "providers"), []);
  const [creating, setCreating] = useState(false);
  const columns: Column<Provider>[] = [
    {
      head: t("Name", "名称"),
      cell: (p) => (
        <a className="text-label-14 text-accent-ink hover:underline" href={`#/providers/${enc(p.name)}`}>
          {p.name}
        </a>
      ),
    },
    { head: t("Preset", "预设"), cell: (p) => <Mono>{p.preset || t("custom", "自定义")}</Mono> },
    { head: t("APIs", "接口"), cell: (p) => <span className="text-muted">{Object.keys(p.resolved_endpoints ?? p.endpoints ?? {}).join(", ") || "—"}</span> },
    {
      head: t("Credentials", "凭据"),
      cell: (p) => {
        const all = p.credentials ?? [];
        const on = all.filter((c) => !c.disabled).length;
        return all.length === 0 ? <span className="text-muted">{t("none", "无")}</span> : <span>{on === all.length ? all.length : `${on} / ${all.length}`}</span>;
      },
    },
    { head: t("State", "状态"), cell: (p) => <ProviderState p={p} /> },
  ];
  return (
    <>
      <PageHeader
        title={t("Providers", "供应商")}
        description={t("Upstream APIs and their credential pools. Secrets are write-only: weir seals them and never shows them again.", "上游 API 及其凭据池。密钥只写不读：weir 加密保存，之后不再显示。")}
        actions={
          <Button tone="primary" icon={Plus} onClick={() => setCreating(true)}>
            {t("Add provider", "添加供应商")}
          </Button>
        }
      />
      <ErrorNote error={list.error} />
      <Card>
        <Table rows={list.data ?? []} loading={list.loading} columns={columns} rowKey={(p) => p.id} empty={t("No providers yet. Add one to start routing.", "还没有供应商，添加一个后才能配置路由。")} />
      </Card>
      <CreateProvider open={creating} onClose={() => setCreating(false)} onCreated={(p) => go(`providers/${enc(p.name)}`)} />
    </>
  );
}

function ProviderState({ p }: { p: Provider }) {
  const t = useT();
  if (p.disabled) return <Badge tone="danger">{p.disabled_by === "auto" ? t("turned off by weir", "已自动停用") : t("off", "已停用")}</Badge>;
  if ((p.credentials ?? []).some((c) => c.disabled)) return <Badge tone="warning">{t("some credentials off", "部分凭据停用")}</Badge>;
  return <Badge tone="success">{t("on", "启用")}</Badge>;
}

function CreateProvider({ open, onClose, onCreated }: { open: boolean; onClose: () => void; onCreated: (p: Provider) => void }) {
  const t = useT();
  const presets = useLoad(() => api.get<{ presets: Preset[] }>("/weir/v1/admin/presets").then((r) => r.presets), []);
  const [preset, setPreset] = useState("anthropic");
  const [name, setName] = useState("");
  const [secret, setSecret] = useState("");
  const [options, setOptions] = useState<Record<string, string>>({});
  const [endpoint, setEndpoint] = useState("");
  const [dialect, setDialect] = useState("openai");
  const chosen = presets.data?.find((p) => p.id === preset);
  const custom = preset === "";
  const codex = preset === "codex";
  const chatGPT = preset === "chatgpt-plan";
  return (
    <FormModal
      title={t("Add provider", "添加供应商")}
      open={open}
      onClose={onClose}
      submit={t("Add", "添加")}
      onSubmit={async () => {
        const body: Record<string, unknown> = { name: name || preset };
        if (!custom) body.preset = preset;
        else body.endpoints = { [dialect]: endpoint };
        if (secret && !codex && !chatGPT) body.credential = secret;
        const opts = Object.fromEntries(Object.entries(options).filter(([, v]) => v));
        if (Object.keys(opts).length) body.options = opts;
        const p = await api.post<Provider>("/weir/v1/admin/providers", body);
        setName("");
        setSecret("");
        onCreated(p);
      }}
    >
      <Field label={t("Preset", "预设")}>
        <Combo
          value={preset}
          onValueChange={(v) => {
            setPreset(v);
            setOptions({});
          }}
          options={[...(presets.data ?? []).map((p): [string, string] => [p.id, p.name]), ["", t("Custom endpoint", "自定义接口")]]}
        />
      </Field>
      <Field label={t("Name", "名称")} hint={t("Routes refer to the provider by this name.", "路由通过这个名称引用供应商。")}>
        <Input value={name} placeholder={preset || "my-relay"} onChange={(e) => setName(e.target.value)} />
      </Field>
      {custom && (
        <div className="grid grid-cols-[10rem_1fr] gap-3">
          <Field label={t("API", "接口")}>
            <Select value={dialect} onValueChange={(v) => setDialect(v)} options={["openai", "responses", "anthropic", "gemini"]} />
          </Field>
          <Field label={t("Base URL", "基础 URL")}>
            <Input value={endpoint} placeholder="https://example.com/v1" onChange={(e) => setEndpoint(e.target.value)} />
          </Field>
        </div>
      )}
      {(chosen?.options ?? []).map((o) => (
        <Field key={o} label={o}>
          <Input value={options[o] ?? ""} onChange={(e) => setOptions({ ...options, [o]: e.target.value })} />
        </Field>
      ))}
      {codex ? (
        <p className="text-copy-14 text-muted">{t("Users sign in with ChatGPT in their Codex client.", "用户在 Codex 客户端中使用 ChatGPT 登录。")}</p>
      ) : chatGPT ? (
        <p className="text-copy-14 text-muted">{t("After creating the provider, link your account with a browser authorization.", "创建供应商后，通过浏览器授权绑定账号。")}</p>
      ) : <Field
        label={t("Credential", "凭据")}
        hint={chosen?.platform ? t("See the README for the platform's credential format.", "平台凭据格式见 README。") : t("An API key. Leave empty for a provider that takes none, such as a local Ollama.", "API key。像本地 Ollama 这类不需要密钥的可以留空。")}
      >
        {chosen?.platform === "vertex" ? (
          <TextArea value={secret} placeholder='{"type": "service_account", ...}' onChange={(e) => setSecret(e.target.value)} />
        ) : (
          <Input type="password" autoComplete="off" value={secret} onChange={(e) => setSecret(e.target.value)} />
        )}
      </Field>}
      {preset === "anthropic" && (
        <a className="text-copy-14 underline" href="https://console.anthropic.com/settings/keys" target="_blank" rel="noreferrer">
          {t("Open Claude Console to create an API key", "打开 Claude Console 创建 API Key")}
        </a>
      )}
    </FormModal>
  );
}

function ProviderDetail({ name }: { name: string }) {
  const t = useT();
  const path = `/weir/v1/admin/providers/${enc(name)}`;
  const p = useLoad(() => api.get<Provider>(path), [path]);
  const quota = useLoad(() => api.get<{ quotas: Quota[] }>(`${path}/quota`).then((r) => r.quotas).catch(() => [] as Quota[]), [path]);
  const [editing, setEditing] = useState(false);
  const v = p.data;
  return (
    <>
      <PageHeader
        title={name}
        description={
          <BackLink href="#/providers">{t("All providers", "全部供应商")}</BackLink>
        }
        actions={
          v && (
            <>
              <Button icon={Pencil} onClick={() => setEditing(true)}>{t("Edit settings", "编辑设置")}</Button>
              <Button
                icon={Power}
                onClick={async () => {
                  await api.patch(path, { disabled: !v.disabled });
                  p.reload();
                }}
              >
                {v.disabled ? t("Turn on", "启用") : t("Turn off", "停用")}
              </Button>
              <Confirm
                text={t(`Delete provider ${name} and its credentials? Routes that use it stop working.`, `删除供应商 ${name} 及其所有凭据？使用它的路由将无法工作。`)}
                onConfirm={async () => {
                  await api.del(path);
                  go("providers");
                }}
              >
                {(open) => (
                  <Button tone="danger" icon={Trash2} onClick={open}>
                    {t("Delete", "删除")}
                  </Button>
                )}
              </Confirm>
            </>
          )
        }
      />
      <ErrorNote error={p.error} />
      {v && (
        <div className="flex flex-col gap-4">
          {v.disabled && (
            <ErrorNote error={`${t("Turned off", "已停用")}${v.disabled_reason ? `: ${v.disabled_reason}` : ""}${v.disabled_by === "auto" ? t(" — weir turned it off and probes it to bring it back.", "，由 weir 自动停用，会持续探测并自动恢复。") : ""}`} />
          )}
          <Card title={t("Endpoints", "接口地址")}>
            <dl className="grid grid-cols-[8rem_1fr] gap-x-4 gap-y-2 px-4 py-3 text-copy-14">
              {Object.entries(v.resolved_endpoints ?? v.endpoints ?? {}).map(([k, u]) => (
                <div key={k} className="contents">
                  <dt className="text-muted">{k}</dt>
                  <dd>
                    <Mono>{u}</Mono>
                  </dd>
                </div>
              ))}
              {v.proxy && (
                <div className="contents">
                  <dt className="text-muted">{t("proxy", "代理")}</dt>
                  <dd>
                    <Mono>{v.proxy}</Mono>
                  </dd>
                </div>
              )}
            </dl>
          </Card>
          {v.preset === "chatgpt-plan" && <ChatGPTLink path={path} reload={p.reload} />}
          {v.preset !== "codex" && <Credentials provider={v} reload={p.reload} />}
          {(quota.data?.length ?? 0) > 0 && <Quotas path={path} quotas={quota.data!} reload={quota.reload} />}
          {v.preset === "codex" ? (
            <Card title={t("ChatGPT sign-in", "ChatGPT 登录")}>
              <p className="px-4 py-3 text-copy-14">{t("Test from a signed-in Codex client using /v1/codex as its gateway path.", "请在已登录的 Codex 客户端中测试，网关路径设为 /v1/codex。")}</p>
            </Card>
          ) : v.preset !== "chatgpt-plan" && <TestPanel path={path} credentials={v.credentials ?? []} />}
          <EditProvider open={editing} provider={v} path={path} onClose={() => setEditing(false)} onSaved={p.reload} />
        </div>
      )}
    </>
  );
}

function ChatGPTLink({ path, reload }: { path: string; reload: () => void }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const [url, setURL] = useState("");
  const [callback, setCallback] = useState("");
  const [label, setLabel] = useState("");
  const [starting, setStarting] = useState(false);
  const [failure, setFailure] = useState<unknown>(null);
  const close = () => {
    setOpen(false);
    setURL("");
    setCallback("");
    setLabel("");
    setFailure(null);
  };
  return (
    <Card title={t("ChatGPT account", "ChatGPT 账号")}>
      <div className="px-4 py-3">
        <Button onClick={() => setOpen(true)}>{t("Link ChatGPT account", "绑定 ChatGPT 账号")}</Button>
        <FormModal
          title={t("Link ChatGPT account", "绑定 ChatGPT 账号")}
          open={open}
          onClose={close}
          submit={t("Complete authorization", "完成授权")}
          onSubmit={async () => {
            await api.post(`${path}/oauth/complete`, { label: label.trim(), callback: callback.trim() });
            close();
            reload();
          }}
        >
          <Button
            type="button"
            disabled={starting}
            onClick={async () => {
              const popup = window.open("about:blank", "_blank");
              if (popup) popup.opener = null;
              setStarting(true);
              setFailure(null);
              setURL("");
              setCallback("");
              try {
                const r = await api.post<{ authorization_url: string }>(`${path}/oauth/start`, {});
                setURL(r.authorization_url);
                popup?.location.replace(r.authorization_url);
              } catch (error) {
                popup?.close();
                setFailure(error);
              } finally {
                setStarting(false);
              }
            }}
          >
            {url ? t("Generate a new link", "重新生成链接") : t("Generate sign-in link", "生成登录链接")}
          </Button>
          {failure != null && <ErrorNote error={String(failure)} />}
          {url && (
            <a className="text-copy-14 underline" href={url} target="_blank" rel="noreferrer">{t("Open ChatGPT authorization", "打开 ChatGPT 授权页")}</a>
          )}
          <Field label={t("Account label", "账号名称")}>
            <Input required value={label} onChange={(e) => setLabel(e.target.value)} />
          </Field>
          <Field label={t("Callback URL", "回调地址")} hint={t("After signing in, copy the full loopback URL from the browser address bar, even if the page cannot open.", "登录后，从浏览器地址栏复制完整的本地回调地址。即使页面打不开，也可以复制地址。")}>
            <TextArea required autoComplete="off" value={callback} onChange={(e) => setCallback(e.target.value)} />
          </Field>
        </FormModal>
      </div>
    </Card>
  );
}

function Credentials({ provider, reload }: { provider: Provider; reload: () => void }) {
  const t = useT();
  const chatGPT = provider.preset === "chatgpt-plan";
  const path = `/weir/v1/admin/providers/${enc(provider.name)}/credentials`;
  const [adding, setAdding] = useState(false);
  const [label, setLabel] = useState("");
  const [secret, setSecret] = useState("");
  const [weight, setWeight] = useState("");
  const [concurrency, setConcurrency] = useState("");
  const [rotating, setRotating] = useState<Credential | null>(null);
  const update = async (c: Credential, patch: Record<string, unknown>) => {
    await api.patch(`${path}/${enc(c.label)}`, patch);
    reload();
  };
  const columns: Column<Credential>[] = [
    { head: t("Label", "标签"), cell: (c) => <span className="text-label-14 whitespace-nowrap">{c.label}</span> },
    {
      head: t("Weight", "权重"),
      cell: (c) => (
        <InlineNumber label={t("Weight", "权重")} value={c.weight ?? 0} save={(weight) => update(c, { weight })} />
      ),
    },
    {
      head: t("Concurrency", "并发上限"),
      cell: (c) => <InlineNumber label={t("Concurrency limit", "并发上限")} value={c.max_concurrency} save={(max_concurrency) => update(c, { max_concurrency })} />,
    },
    {
      head: t("State", "状态"),
      cell: (c) =>
        c.disabled ? (
          <span className="flex flex-wrap items-center gap-2">
            <Badge tone="danger">{c.disabled_by === "auto" ? t("refused by provider", "被上游拒绝") : t("off", "已停用")}</Badge>
            <span className="text-label-12 text-muted">{c.disabled_reason}</span>
          </span>
        ) : (
          <Badge tone="success">{t("on", "启用")}</Badge>
        ),
    },
    {
      head: "",
      align: "right",
      cell: (c) => (
        <div className="flex justify-end gap-1.5">
          <Button small icon={c.disabled ? Power : Ban} onClick={() => update(c, { disabled: !c.disabled })}>
            {c.disabled ? t("Turn on", "启用") : t("Turn off", "停用")}
          </Button>
          {!chatGPT && <Button small icon={KeyRound} onClick={() => setRotating(c)}>
            {t("Replace secret", "更换密钥")}
          </Button>}
          <Confirm
            text={t(`Remove credential ${c.label}?`, `移除凭据 ${c.label}？`)}
            onConfirm={async () => {
              await api.del(`${path}/${enc(c.label)}`);
              reload();
            }}
          >
            {(open) => (
              <Button small tone="danger" icon={Trash2} onClick={open}>
                {t("Remove", "移除")}
              </Button>
            )}
          </Confirm>
        </div>
      ),
    },
  ];
  return (
    <Card
      title={t("Credential pool", "凭据池")}
      actions={
        !chatGPT && <Button small tone="primary" icon={Plus} onClick={() => setAdding(true)}>
          {t("Add credential", "添加凭据")}
        </Button>
      }
    >
      <p className="border-b border-line px-4 py-2.5 text-copy-14 text-muted">
        {chatGPT ? t("A linked account is available to keys owned by the member who authorized it.", "仅绑定该账号的成员可用自己的 Weir Key 调用。") : t(
          "Each request takes an enabled credential by weight. A rate limit cools only the credential that got it; a refused key is turned off.",
          "每个请求按权重选择一个启用的凭据。限流只冷却触发它的凭据；被拒绝的密钥会自动停用。",
        )}
      </p>
      <Table rows={provider.credentials ?? []} columns={columns} rowKey={(c) => c.id} empty={chatGPT ? t("No accounts linked.", "还没有绑定账号。") : t("No credentials: requests go out without one.", "没有凭据：请求将不带密钥发出。")} />
      <FormModal
        title={t("Add credential", "添加凭据")}
        open={adding}
        onClose={() => setAdding(false)}
        submit={t("Add", "添加")}
        onSubmit={async () => {
          await api.post(path, { label, secret, ...(weight ? { weight: Number(weight) } : {}), max_concurrency: Number(concurrency) });
          setLabel("");
          setSecret("");
          setWeight("");
          setConcurrency("");
          reload();
        }}
      >
        <Field label={t("Label", "标签")}>
          <Input value={label} onChange={(e) => setLabel(e.target.value)} placeholder="team-b" />
        </Field>
        <Field label={t("Secret", "密钥")}>
          <Input type="password" autoComplete="off" value={secret} onChange={(e) => setSecret(e.target.value)} />
        </Field>
        <Field label={t("Weight", "权重")} hint={t("Optional; credentials share requests in proportion to their weights.", "可选；凭据按权重比例分摊请求。")}>
          <NumberInput min={0} value={weight} onValueChange={(n) => setWeight(n === null ? "" : String(n))} />
        </Field>
        <Field label={t("Concurrency", "并发上限")} hint={t("Across all gateway instances. Zero allows unlimited concurrent requests.", "所有网关实例共享该上限，0 表示不限并发。")}>
          <NumberInput min={0} value={concurrency} placeholder="0" onValueChange={(n) => setConcurrency(n === null ? "" : String(n))} />
        </Field>
      </FormModal>
      <FormModal
        title={t(`Replace secret of ${rotating?.label ?? ""}`, `更换 ${rotating?.label ?? ""} 的密钥`)}
        open={rotating !== null}
        onClose={() => setRotating(null)}
        onSubmit={async () => {
          await update(rotating!, { secret });
          setSecret("");
        }}
      >
        <p className="text-copy-14 text-muted">{t("A new secret turns back on a credential weir turned off.", "新密钥会让被 weir 自动停用的凭据重新启用。")}</p>
        <Field label={t("New secret", "新密钥")}>
          <Input type="password" autoComplete="off" value={secret} onChange={(e) => setSecret(e.target.value)} />
        </Field>
      </FormModal>
    </Card>
  );
}

function Quotas({ path, quotas, reload }: { path: string; quotas: Quota[]; reload: () => void }) {
  const t = useT();
  const [busy, setBusy] = useState(false);
  const columns: Column<Quota>[] = [
    { head: t("Credential", "凭据"), cell: (q) => q.credential },
    {
      head: t("Allowance", "额度"),
      cell: (q) =>
        q.error ? (
          <span className="text-danger">{q.error}</span>
        ) : (
          <div className="flex flex-col gap-2">
            {(q.windows ?? []).map((w) => (
              <Meter key={w.name} used={w.used} limit={w.limit} label={<><span>{w.name}</span><span>{w.resets_at ? `${t("renews", "重置")} ${relative(w.resets_at)}` : ""}</span></>} />
            ))}
            {q.balance !== undefined && (
              <span>
                {t("Balance", "余额")} {q.balance.toLocaleString()} {q.currency}
              </span>
            )}
          </div>
        ),
    },
    { head: t("State", "状态"), cell: (q) => (q.exhausted ? <Badge tone="danger">{t("spent", "已用尽")}</Badge> : <Badge tone="success">{t("available", "可用")}</Badge>) },
    { head: t("Read", "读取于"), cell: (q) => <span className="text-muted">{time(q.read_at)}</span> },
  ];
  return (
    <Card
      title={t("Quotas", "额度")}
      actions={
        <Button
          small
          icon={RefreshCw}
          busy={busy}
          onClick={async () => {
            setBusy(true);
            try {
              await api.post(`${path}/quota/refresh`);
              reload();
            } finally {
              setBusy(false);
            }
          }}
        >
          {t("Read now", "立即读取")}
        </Button>
      }
    >
      <Table rows={quotas} columns={columns} rowKey={(q) => q.credential_id ?? q.credential ?? ""} />
    </Card>
  );
}

interface ProbeResult {
  dialect: string;
  url: string;
  ok: boolean;
  status?: number;
  latency_ms: number;
  error?: string;
  output?: string;
}

function TestPanel({ path, credentials }: { path: string; credentials: Credential[] }) {
  const t = useT();
  const [model, setModel] = useState("");
  const [credential, setCredential] = useState("");
  const [busy, setBusy] = useState(false);
  const [results, setResults] = useState<ProbeResult[] | null>(null);
  const [error, setError] = useState<Error | null>(null);
  return (
    <Card title={t("Test", "测试")}>
      <form
        className="flex flex-wrap items-end gap-3 px-4 py-3"
        onSubmit={async (e) => {
          e.preventDefault();
          setBusy(true);
          setError(null);
          try {
            const r = await api.post<{ results: ProbeResult[] }>(`${path}/test`, { model, credential });
            setResults(r.results);
          } catch (err) {
            setError(err as Error);
          } finally {
            setBusy(false);
          }
        }}
      >
        <div className="min-w-56 flex-1">
          <Field label={t("Model", "模型")}>
            <Input value={model} required placeholder="claude-sonnet-4-5" onChange={(e) => setModel(e.target.value)} />
          </Field>
        </div>
        {credentials.length > 1 && (
          <div className="w-48">
            <Field label={t("Credential", "凭据")}>
              <Select value={credential} onValueChange={(v) => setCredential(v)} options={[["", t("any", "任意")], ...credentials.map((c): [string, string] => [c.label, c.label])]} />
            </Field>
          </div>
        )}
        <Button type="submit" tone="primary" icon={FlaskConical} busy={busy} disabled={!model}>
          {busy ? t("Testing…", "测试中…") : t("Send a test request", "发送测试请求")}
        </Button>
      </form>
      <div className="px-4 pb-3">
        <ErrorNote error={error} />
      </div>
      {results && (
        <ul className="divide-y divide-line border-t border-line">
          {results.map((r) => (
            <li key={r.dialect + r.url} className="flex flex-col gap-1 px-4 py-2.5 text-copy-14">
              <div className="flex flex-wrap items-center gap-2">
                <Badge tone={r.ok ? "success" : "danger"}>{r.ok ? "OK" : r.status || t("failed", "失败")}</Badge>
                <Mono>{r.dialect}</Mono>
                <span className="text-muted">{r.latency_ms} ms</span>
              </div>
              {(r.output || r.error) && <p className={r.ok ? "text-muted" : "text-danger"}>{r.output || r.error}</p>}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

// EditProvider edits the settings that have no form of their own, as
// JSON: endpoints, headers, options, proxy, quota source and rewrite
// rules. Each member sent replaces the stored one whole.
function EditProvider({ open, provider, path, onClose, onSaved }: { open: boolean; provider: Provider; path: string; onClose: () => void; onSaved: () => void }) {
  const t = useT();
  const editable = (p: Provider) => ({
    endpoints: p.endpoints ?? {},
    headers: p.headers ?? {},
    options: p.options ?? {},
    proxy: p.proxy ?? "",
    no_probe: p.no_probe ?? false,
    quota: p.quota ?? null,
    rewrite: p.rewrite ?? [],
  });
  const json = useJSON(editable(provider));
  const [lastOpen, setLastOpen] = useState(false);
  if (open !== lastOpen) {
    setLastOpen(open);
    if (open) json.reset(editable(provider));
  }
  return (
    <FormModal
      wide
      title={t("Edit provider settings", "编辑供应商设置")}
      open={open}
      onClose={onClose}
      onSubmit={async () => {
        await api.patch(path, json.parse());
        onSaved();
      }}
    >
      <p className="text-copy-14 text-muted">
        {t("Endpoints override the preset's. Header values are visible to admins, so keep secrets in credentials. See the README for quota sources and rewrite rules.", "endpoints 会覆盖预设的地址。headers 对管理员可见，密钥请放在凭据里。额度来源和改写规则的写法见 README。")}
      </p>
      <TextArea tall spellCheck={false} value={json.text} onChange={(e) => json.setText(e.target.value)} />
    </FormModal>
  );
}
