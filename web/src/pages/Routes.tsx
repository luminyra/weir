import { Braces, Pencil, Plus, RefreshCw, Trash2, X } from "lucide-react";
import { useState } from "react";

import { api, enc, type PresetModel, type Provider, type Route, type Target, type TargetStatus } from "../lib/api";
import { relative } from "../lib/format";
import { type T, useT } from "../lib/lang";
import { brief, presetModelsPath } from "../lib/presets";
import { go } from "../lib/router";
import { listAll, useLoad } from "../lib/use";
import { BackLink, Badge, Button, Card, Combo, type Column, Confirm, ErrorNote, Field, FormModal, IconButton, Input, Mono, NumberInput, PageHeader, Select, Suggest, type Suggestion, Table, TextArea, useJSON } from "../ui/kit";

const kinds = ["chat", "embedding", "rerank", "transcription", "speech"];

function strategies(t: T): [string, string][] {
  return [
    ["priority", t("priority — highest priority first, failover down", "priority：优先级高的先用，失败依次下沉")],
    ["weighted", t("weighted — spread by weight", "weighted：按权重分流")],
    ["fastest", t("fastest — lowest measured latency", "fastest：实测最快优先")],
    ["quota", t("quota — allowance that renews soonest", "quota：优先用最早重置的额度")],
    ["least_loaded", t("least_loaded — lowest share of occupied slots", "least_loaded：优先用并发占比最低的凭据")],
  ];
}

function stickiness(t: T): [string, string][] {
  return [
    ["auto", t("auto — while the prompt cache is warm", "auto：提示缓存有效期内保持")],
    ["session", t("session — for the whole session", "session：整个会话保持")],
    ["off", t("off", "off：不保持")],
  ];
}

export function Routes({ route }: { route: string }) {
  const name = route.split("/")[1];
  return name ? <RouteDetail name={decodeURIComponent(name)} /> : <RouteList />;
}

function describeTarget(x: Target): string {
  return x.route ? `→ ${x.route}` : `${x.provider}/${x.model}`;
}

function RouteList() {
  const t = useT();
  const list = useLoad(() => listAll<Route>("/weir/v1/admin/routes", "routes"), []);
  const [creating, setCreating] = useState(false);
  const columns: Column<Route>[] = [
    {
      head: t("Model name", "模型名"),
      cell: (r) => (
        <a className="text-label-14 text-accent-ink hover:underline" href={`#/routes/${enc(r.name)}`}>
          {r.name}
        </a>
      ),
    },
    { head: t("Kind", "类型"), cell: (r) => <Badge>{r.kind}</Badge> },
    { head: t("Strategy", "策略"), cell: (r) => <Mono>{r.strategy}</Mono> },
    {
      head: t("Targets", "目标"),
      cell: (r) => (
        <span className="text-muted">
          {r.targets.slice(0, 3).map(describeTarget).join(", ")}
          {r.targets.length > 3 ? ` +${r.targets.length - 3}` : ""}
        </span>
      ),
    },
  ];
  return (
    <>
      <PageHeader
        title={t("Routes", "路由")}
        description={t("A route is a model name that clients ask for, served by provider models or other routes.", "路由就是客户端请求的模型名，由一个或多个供应商模型或其他路由来提供服务。")}
        actions={
          <Button tone="primary" icon={Plus} onClick={() => setCreating(true)}>
            {t("Add route", "添加路由")}
          </Button>
        }
      />
      <ErrorNote error={list.error} />
      <Card>
        <Table rows={list.data ?? []} loading={list.loading} columns={columns} rowKey={(r) => r.id} empty={t("No routes yet.", "还没有路由。")} />
      </Card>
      <RouteEditor
        open={creating}
        onClose={() => setCreating(false)}
        onSaved={(r) => go(`routes/${enc(r.name)}`)}
      />
    </>
  );
}

function RouteDetail({ name }: { name: string }) {
  const t = useT();
  const path = `/weir/v1/admin/routes/${enc(name)}`;
  const r = useLoad(() => api.get<Route>(path), [path]);
  const status = useLoad(() => api.get<{ status: TargetStatus[] }>(`${path}/status`).then((s) => s.status), [path]);
  const [editing, setEditing] = useState(false);
  const [json, setJson] = useState(false);
  const v = r.data;

  const columns: Column<TargetStatus>[] = [
    { head: t("Provider model", "供应商模型"), cell: (s) => <Mono>{`${s.provider}/${s.model}`}</Mono> },
    { head: t("Credential", "凭据"), cell: (s) => <span className="whitespace-nowrap">{s.credential ?? "—"}</span> },
    { head: t("Via", "经由"), cell: (s) => <span className="text-muted">{s.via?.join(" → ") ?? ""}</span> },
    { head: t("Priority", "优先级"), align: "right", cell: (s) => s.priority ?? 0 },
    { head: t("Weight", "权重"), align: "right", cell: (s) => s.weight ?? "—" },
    { head: t("First token", "首 token"), align: "right", cell: (s) => (s.ttft_ms ? `${s.ttft_ms} ms` : "—") },
    { head: t("Tokens/s", "Token/秒"), align: "right", cell: (s) => (s.tokens_per_second ? s.tokens_per_second.toFixed(0) : "—") },
    {
      head: t("State", "状态"),
      cell: (s) =>
        s.available ? (
          <Badge tone="success">{t("available", "可用")}</Badge>
        ) : (
          <span className="flex flex-wrap items-center gap-2">
            <Badge tone="warning">{t("resting", "冷却中")}</Badge>
            <span className="text-label-12 text-muted">
              {s.rate_limited ? t("rate limited", "被限流") : ""} {s.cooling_until ? `· ${t("until", "直到")} ${relative(s.cooling_until)}` : ""}
            </span>
          </span>
        ),
    },
  ];

  return (
    <>
      <PageHeader
        title={name}
        description={
          <BackLink href="#/routes">{t("All routes", "全部路由")}</BackLink>
        }
        actions={
          v && (
            <>
              <Button icon={Pencil} onClick={() => setEditing(true)}>{t("Edit", "编辑")}</Button>
              <Button icon={Braces} onClick={() => setJson(true)}>{t("Edit as JSON", "以 JSON 编辑")}</Button>
              <Confirm
                text={t(`Delete route ${name}? Clients asking for it get an error.`, `删除路由 ${name}？请求它的客户端会收到错误。`)}
                onConfirm={async () => {
                  await api.del(path);
                  go("routes");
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
      <ErrorNote error={r.error ?? status.error} />
      {v && (
        <div className="flex flex-col gap-4">
          <Card title={t("Settings", "设置")}>
            <dl className="grid grid-cols-[9rem_1fr] gap-x-4 gap-y-2 px-4 py-3 text-copy-14">
              <dt className="text-muted">{t("Kind", "类型")}</dt>
              <dd>{v.kind}</dd>
              <dt className="text-muted">{t("Strategy", "策略")}</dt>
              <dd>{strategies(t).find(([k]) => k === v.strategy)?.[1] ?? v.strategy}</dd>
              <dt className="text-muted">{t("Capacity queue", "容量等待队列")}</dt>
              <dd>{v.queue_limit ? t(`${v.queue_limit} requests / ${v.queue_wait_ms} ms`, `${v.queue_limit} 个请求 / ${v.queue_wait_ms} 毫秒`) : t("Off", "关闭")}</dd>
              <dt className="text-muted">{t("Stickiness", "会话保持")}</dt>
              <dd>{stickiness(t).find(([k]) => k === v.stickiness)?.[1] ?? v.stickiness}</dd>
              {v.description && (
                <>
                  <dt className="text-muted">{t("Description", "描述")}</dt>
                  <dd>{v.description}</dd>
                </>
              )}
              <dt className="text-muted">{t("Rewrite rules", "改写规则")}</dt>
              <dd>{v.rewrite?.length ?? 0}</dd>
            </dl>
          </Card>
          <Card
            title={t("Live status", "实时状态")}
            actions={
              <Button small icon={RefreshCw} onClick={status.reload}>
                {t("Refresh", "刷新")}
              </Button>
            }
          >
            <Table rows={status.data ?? []} loading={status.loading} columns={columns} rowKey={(s) => `${s.provider}/${s.model}/${s.credential ?? ""}/${s.via?.join(">") ?? ""}`} />
          </Card>
          <RouteEditor
            open={editing}
            route={v}
            onClose={() => setEditing(false)}
            onSaved={() => {
              r.reload();
              status.reload();
            }}
          />
          <RouteJSON open={json} route={v} path={path} onClose={() => setJson(false)} onSaved={r.reload} />
        </div>
      )}
    </>
  );
}

// RouteEditor creates a route, or edits one's name, strategy and targets;
// rewrite rules stay as they are.
function RouteEditor({ open, route, onClose, onSaved }: { open: boolean; route?: Route; onClose: () => void; onSaved: (r: Route) => void }) {
  const t = useT();
  const providers = useLoad(() => (open ? listAll<Provider>("/weir/v1/admin/providers", "providers") : Promise.resolve([])), [open]);
  const routes = useLoad(() => (open ? listAll<Route>("/weir/v1/admin/routes", "routes") : Promise.resolve([])), [open]);
  const known = useLoad(() => (open ? api.get<{ models: PresetModel[] }>(presetModelsPath).then((r) => r.models ?? []) : Promise.resolve([])), [open]);
  const blank = (): Route => ({ id: "", name: "", kind: "chat", strategy: "priority", stickiness: "auto", targets: [{ provider: "", model: "" }] });
  const [form, setForm] = useState<Route>(route ?? blank());
  const [lastOpen, setLastOpen] = useState(false);
  if (open !== lastOpen) {
    setLastOpen(open);
    if (open) setForm(route ? structuredClone(route) : blank());
  }
  const set = (patch: Partial<Route>) => setForm({ ...form, ...patch });
  const setTarget = (i: number, patch: Partial<Target>) => set({ targets: form.targets.map((x, j) => (j === i ? { ...x, ...patch } : x)) });
  const providerNames = (providers.data ?? []).map((p) => p.name);
  const routeNames = (routes.data ?? []).map((r) => r.name).filter((n) => n !== form.name);
  // The known models of a target's provider, of the route's kind, with
  // their price and context; any provider's when its preset has none.
  const suggestions = (provider?: string): Suggestion[] => {
    const preset = (providers.data ?? []).find((p) => p.name === provider)?.preset;
    const kind = (m: PresetModel) => (m.kind ?? "chat") === form.kind;
    let list = (known.data ?? []).filter((m) => kind(m) && m.preset === preset);
    if (list.length === 0) list = (known.data ?? []).filter(kind);
    const seen = new Set<string>();
    return list.filter((m) => !seen.has(m.model) && seen.add(m.model)).map((m) => ({ value: m.model, detail: brief(m) }));
  };

  return (
    <FormModal
      wide
      title={route ? t(`Edit ${route.name}`, `编辑 ${route.name}`) : t("Add route", "添加路由")}
      open={open}
      onClose={onClose}
      onSubmit={async () => {
        const targets = form.targets
          .filter((x) => x.route || (x.provider && x.model))
          .map((x) => (x.route ? { route: x.route, priority: x.priority || undefined, weight: x.weight || undefined } : { provider: x.provider, model: x.model, priority: x.priority || undefined, weight: x.weight || undefined }));
        const body = { name: form.name, description: form.description ?? "", kind: form.kind, strategy: form.strategy, stickiness: form.stickiness, queue_limit: form.queue_limit ?? 0, queue_wait_ms: form.queue_wait_ms ?? 0, targets };
        const saved = route ? await api.patch<Route>(`/weir/v1/admin/routes/${enc(route.name)}`, body) : await api.post<Route>("/weir/v1/admin/routes", body);
        onSaved(saved);
      }}
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t("Model name", "模型名")} hint={t("What clients put in model.", "客户端在 model 字段里填写的值。")}>
          <Input value={form.name} required onChange={(e) => set({ name: e.target.value })} placeholder="sonnet" />
        </Field>
        <Field label={t("Kind", "类型")}>
          <Select value={form.kind} disabled={!!route} onValueChange={(v) => set({ kind: v })} options={kinds} />
        </Field>
        <Field label={t("Strategy", "策略")}>
          <Select value={form.strategy} onValueChange={(v) => set({ strategy: v })} options={strategies(t)} />
        </Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t("Queue limit", "最大排队数")} hint={t("Per gateway instance. Set both queue fields to zero to turn it off.", "每个网关副本独立计数。两项都填 0 可关闭。")}>
            <NumberInput min={0} max={128} value={form.queue_limit ?? 0} onValueChange={(n) => set({ queue_limit: n ?? 0 })} />
          </Field>
          <Field label={t("Maximum wait (ms)", "最长等待（毫秒）")}>
            <NumberInput min={0} max={10000} step={100} value={form.queue_wait_ms ?? 0} onValueChange={(n) => set({ queue_wait_ms: n ?? 0 })} />
          </Field>
        </div>
        <Field label={t("Stickiness", "会话保持")}>
          <Select value={form.stickiness} onValueChange={(v) => set({ stickiness: v })} options={stickiness(t)} />
        </Field>
      </div>
      <Field label={t("Description", "描述")}>
        <Input value={form.description ?? ""} onChange={(e) => set({ description: e.target.value })} />
      </Field>
      <div className="flex flex-col gap-2">
        <span className="text-label-12 text-muted">{t("Targets", "目标")}</span>
        {form.targets.map((x, i) => {
          const nested = x.route !== undefined;
          return (
            <div key={i} className="grid grid-cols-[7rem_1fr_1fr_5.5rem_5.5rem_auto] items-center gap-2">
              <Select
                aria-label={t("Target type", "目标类型")}
                value={nested ? "route" : "model"}
                onValueChange={(v) => setTarget(i, v === "route" ? { route: "", provider: undefined, model: undefined } : { route: undefined, provider: "", model: "" })}
                options={[
                  ["model", t("model", "模型")],
                  ["route", t("route", "路由")],
                ]}
              />
              {nested ? (
                <div className="col-span-2">
                  <Combo aria-label={t("Route", "路由")} value={x.route ?? ""} onValueChange={(v) => setTarget(i, { route: v })} options={[["", t("route", "路由")], ...routeNames.map((n): [string, string] => [n, n])]} />
                </div>
              ) : (
                <>
                  <Combo aria-label={t("Provider", "供应商")} value={x.provider ?? ""} onValueChange={(v) => setTarget(i, { provider: v })} options={[["", t("provider", "供应商")], ...providerNames.map((n): [string, string] => [n, n])]} />
                  <Suggest aria-label={t("Model", "模型")} value={x.model ?? ""} placeholder={t("upstream model", "上游模型")} items={suggestions(x.provider)} onValueChange={(v) => setTarget(i, { model: v })} />
                </>
              )}
              <NumberInput aria-label={t("Priority", "优先级")} min={0} placeholder="P" value={x.priority ?? ""} onValueChange={(n) => setTarget(i, { priority: n ?? undefined })} />
              <NumberInput aria-label={t("Weight", "权重")} min={0} placeholder="W" value={x.weight ?? ""} onValueChange={(n) => setTarget(i, { weight: n ?? undefined })} />
              <IconButton icon={X} small label={t("Remove target", "移除目标")} onClick={() => set({ targets: form.targets.filter((_, j) => j !== i) })} />
            </div>
          );
        })}
        <div>
          <Button small icon={Plus} onClick={() => set({ targets: [...form.targets, { provider: "", model: "" }] })}>
            {t("Add target", "添加目标")}
          </Button>
        </div>
        <p className="text-label-12 text-muted">{t("P is the priority (higher goes first), W the weight among targets of the same priority.", "P 是优先级（数字大的先用），W 是同优先级目标之间的权重。")}</p>
      </div>
    </FormModal>
  );
}

function RouteJSON({ open, route, path, onClose, onSaved }: { open: boolean; route: Route; path: string; onClose: () => void; onSaved: () => void }) {
  const t = useT();
  const editable = (r: Route) => ({ description: r.description ?? "", strategy: r.strategy, stickiness: r.stickiness, queue_limit: r.queue_limit ?? 0, queue_wait_ms: r.queue_wait_ms ?? 0, targets: r.targets, rewrite: r.rewrite ?? [] });
  const json = useJSON(editable(route));
  const [lastOpen, setLastOpen] = useState(false);
  if (open !== lastOpen) {
    setLastOpen(open);
    if (open) json.reset(editable(route));
  }
  return (
    <FormModal
      wide
      title={t("Edit route as JSON", "以 JSON 编辑路由")}
      open={open}
      onClose={onClose}
      onSubmit={async () => {
        await api.patch(path, json.parse());
        onSaved();
      }}
    >
      <p className="text-copy-14 text-muted">{t("Rewrite rules set, default, cap or remove members of the upstream request; see the README for their form.", "改写规则可以对上游请求的字段做 set、default、cap、remove，写法见 README。")}</p>
      <TextArea tall spellCheck={false} value={json.text} onChange={(e) => json.setText(e.target.value)} />
    </FormModal>
  );
}
