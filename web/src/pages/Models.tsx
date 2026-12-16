import { Pencil, Plus, Search, Trash2 } from "lucide-react";
import { useState } from "react";

import { api, enc, type Model, type PresetModel, type Provider, type Route } from "../lib/api";
import { count, money } from "../lib/format";
import { useT } from "../lib/lang";
import { perMillion, presetModelsPath, rate as priceRate, tokens } from "../lib/presets";
import { listAll, useLoad } from "../lib/use";
import { Badge, Button, Card, type Column, Confirm, ErrorNote, Field, FormModal, IconButton, Input, Mono, NumberInput, PageHeader, Segmented, Select, Table, TextArea, Tip, useJSON, useToast } from "../ui/kit";

interface Unpriced {
  route: string;
  provider: string;
  model: string;
  fallback: boolean;
}

// The meters most prices need; others go through the JSON editor.
const meters = ["input_tokens", "output_tokens", "cache_read_tokens", "cache_write_5m_tokens", "cache_write_1h_tokens"] as const;

function rate(m: Model, meter: string): string | undefined {
  const rates = (m.price as { rates?: Record<string, string> } | undefined)?.rates;
  return rates?.[meter];
}

type Tab = "known" | "yours";

export function Models() {
  const t = useT();
  const [tab, setTab] = useState<Tab>("known");
  const [editing, setEditing] = useState<Model | null>(null);
  const [version, setVersion] = useState(0);
  return (
    <>
      <PageHeader
        title={t("Models & prices", "模型与价格")}
        description={t(
          "weir knows the common models of every provider preset. Your own prices win over the synced catalogs, which win over the built-in prices. Rates are USD per million.",
          "weir 内置了各供应商预设的常用模型。你设置的价格优先于同步的公共目录，公共目录又优先于内置价格。单价为每百万 token 的美元价格。",
        )}
        actions={
          <Segmented
            aria-label={t("View", "视图")}
            value={tab}
            onValueChange={setTab}
            options={[
              ["known", t("Built-in models", "内置模型")],
              ["yours", t("Your prices", "自定义价格")],
            ]}
          />
        }
      />
      {tab === "known" ? (
        <KnownModels
          key={version}
          onOverride={(m) => {
            setEditing(m);
            setTab("yours");
          }}
        />
      ) : (
        <YourModels editing={editing} setEditing={setEditing} onChange={() => setVersion((v) => v + 1)} />
      )}
    </>
  );
}

const sourceBadge: Record<string, ["neutral" | "success" | "warning" | "accent", string, string]> = {
  custom: ["accent", "custom", "自定义"],
  catalog_file: ["neutral", "catalog file", "价格文件"],
  synced: ["neutral", "synced", "已同步"],
  preset: ["success", "built-in", "内置"],
  litellm_file: ["neutral", "LiteLLM file", "LiteLLM 文件"],
};

// KnownModels lists the built-in models of the provider presets with the
// price weir charges for each, and creates their routes in one step.
function KnownModels({ onOverride }: { onOverride: (m: Model) => void }) {
  const t = useT();
  const known = useLoad(() => api.get<{ models: PresetModel[] }>(presetModelsPath).then((r) => r.models ?? []), []);
  const providers = useLoad(() => listAll<Provider>("/weir/v1/admin/providers", "providers"), []);
  const [query, setQuery] = useState("");
  const [preset, setPreset] = useState("");
  const [using, setUsing] = useState<PresetModel[] | null>(null);
  const presets = [...new Set((known.data ?? []).map((m) => m.preset))];
  const q = query.trim().toLowerCase();
  const rows = (known.data ?? []).filter((m) => (!preset || m.preset === preset) && (!q || m.model.toLowerCase().includes(q) || (m.info.name ?? "").toLowerCase().includes(q)));
  const configured = (p: string) => (providers.data ?? []).filter((x) => x.preset === p);
  const cell = (m: PresetModel, meter: string) => {
    const usd = priceRate(m.charged ?? m.price, meter);
    if (usd === undefined) return <span className="text-muted">—</span>;
    const listed = m.price_source === "preset" ? priceRate(m.listed_price, meter) : undefined;
    if (listed === undefined) return perMillion(usd);
    return (
      <Tip content={t(`Listed at ${perMillion(listed, "¥")} per million; pricing.cny_per_usd converts it.`, `官方标价每百万 ${perMillion(listed, "¥")}，按 pricing.cny_per_usd 换算。`)}>
        <span className="cursor-help underline decoration-dotted decoration-1 underline-offset-4">{perMillion(usd)}</span>
      </Tip>
    );
  };
  const columns: Column<PresetModel>[] = [
    {
      head: t("Model", "模型"),
      cell: (m) => (
        <div className="flex min-w-0 flex-col">
          <Mono>{m.model}</Mono>
          <span className="truncate text-label-12 text-muted">
            {[m.info.name && m.info.name !== m.model ? m.info.name : "", m.kind ?? ""].filter(Boolean).join(" · ") || "\u00a0"}
          </span>
        </div>
      ),
    },
    { head: t("Provider", "供应商"), cell: (m) => <span className="whitespace-nowrap">{m.preset}</span> },
    { head: t("Input / M", "输入 / 百万"), align: "right", cell: (m) => cell(m, "input_tokens") },
    { head: t("Output / M", "输出 / 百万"), align: "right", cell: (m) => cell(m, "output_tokens") },
    { head: t("Cache read / M", "缓存读取 / 百万"), align: "right", cell: (m) => cell(m, "cache_read_tokens") },
    { head: t("Context", "上下文"), align: "right", cell: (m) => (m.info.context ? tokens(m.info.context) : "—") },
    {
      head: t("Price from", "价格来源"),
      cell: (m) => {
        const b = m.price_source ? sourceBadge[m.price_source] : undefined;
        return b ? (
          <Tip content={m.price_source === "preset" ? t(`Checked ${m.checked} against the vendor's pricing page.`, `${m.checked} 对照厂商价格页核对。`) : t("Wins over the built-in price.", "优先于内置价格。")}>
            <span>
              <Badge tone={b[0]}>{t(b[1], b[2])}</Badge>
            </span>
          </Tip>
        ) : (
          <Badge tone="warning">{t("unpriced", "未定价")}</Badge>
        );
      },
    },
    {
      head: t("Routes", "路由"),
      cell: (m) => (m.routes?.length ? <span className="flex flex-wrap gap-1">{m.routes.map((r) => <Mono key={r}>{r}</Mono>)}</span> : <span className="text-muted">—</span>),
    },
    {
      head: "",
      align: "right",
      cell: (m) => (
        <div className="flex justify-end gap-1.5">
          {configured(m.preset).length > 0 ? (
            <Button small icon={Plus} onClick={() => setUsing([m])}>
              {t("Route", "建路由")}
            </Button>
          ) : (
            <Tip content={t(`Add a ${m.preset} provider first.`, `请先添加 ${m.preset} 供应商。`)}>
              <span>
                <Button small icon={Plus} disabled>
                  {t("Route", "建路由")}
                </Button>
              </span>
            </Tip>
          )}
          <IconButton
            small
            icon={Pencil}
            label={t("Set your own price", "设置自定义价格")}
            onClick={() => onOverride({ name: m.model, price: (m.charged ?? m.price) as Record<string, unknown> | undefined, context_window: m.info.context, max_output_tokens: m.info.output })}
          />
        </div>
      ),
    },
  ];
  return (
    <>
      <ErrorNote error={known.error ?? providers.error} />
      <Card>
        <div className="flex flex-wrap items-center gap-2 border-b border-line p-3">
          <div className="relative min-w-48 flex-1">
            <Search size={14} aria-hidden="true" className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" />
            <Input compact className="pl-8!" aria-label={t("Search models", "搜索模型")} placeholder={t("Search models", "搜索模型")} value={query} onChange={(e) => setQuery(e.target.value)} />
          </div>
          <div className="w-48">
            <Select compact aria-label={t("Provider", "供应商")} placeholder={t("All providers", "全部供应商")} value={preset} onValueChange={setPreset} options={[["", t("All providers", "全部供应商")] as [string, string], ...presets.map((p): [string, string] => [p, p])]} />
          </div>
          {preset && configured(preset).length > 0 && (
            <Button small tone="primary" icon={Plus} onClick={() => setUsing(rows)}>
              {t(`Route all ${rows.length}`, `为 ${rows.length} 个模型建路由`)}
            </Button>
          )}
        </div>
        <Table rows={rows} loading={known.loading} columns={columns} rowKey={(m) => `${m.preset}/${m.model}`} empty={t("No built-in model matches.", "没有匹配的内置模型。")} />
      </Card>
      <UsePresets models={using} providers={using ? configured(using[0].preset) : []} onClose={() => setUsing(null)} onDone={known.reload} />
    </>
  );
}

// UsePresets creates the routes of built-in models on a provider.
function UsePresets({ models, providers, onClose, onDone }: { models: PresetModel[] | null; providers: Provider[]; onClose: () => void; onDone: () => void }) {
  const t = useT();
  const toast = useToast();
  const [provider, setProvider] = useState("");
  const [last, setLast] = useState<PresetModel[] | null>(null);
  if (models !== last) {
    setLast(models);
    setProvider(providers[0]?.name ?? "");
  }
  return (
    <FormModal
      title={models?.length === 1 ? t(`Route ${models[0].model}`, `为 ${models[0].model} 建路由`) : t(`Route ${models?.length ?? 0} models`, `为 ${models?.length ?? 0} 个模型建路由`)}
      open={models !== null}
      onClose={onClose}
      submit={t("Create", "创建")}
      onSubmit={async () => {
        const r = await api.post<{ created: Route[]; skipped?: { model: string; route?: string; reason: string }[] }>("/weir/v1/admin/presets/routes", { provider, models: models?.map((m) => m.model) });
        const made = r.created.map((x) => x.name).join(", ");
        if (made) toast.success(t(`Created ${made}.`, `已创建 ${made}。`));
        for (const s of r.skipped ?? []) toast.error(`${s.route ?? s.model}: ${s.reason}`);
        onDone();
      }}
    >
      <Field label={t("Provider", "供应商")} hint={t("The routes send requests to this provider.", "路由会把请求发给这个供应商。")}>
        <Select value={provider} onValueChange={setProvider} options={providers.map((p) => p.name)} />
      </Field>
      <div className="flex flex-col gap-1.5">
        <span className="text-label-12 text-muted">{t("Routes", "路由")}</span>
        <ul className="flex flex-col divide-y divide-line rounded-sm bg-sunk shadow-base">
          {models?.map((m) => (
            <li key={m.model} className="flex items-center justify-between gap-3 px-3 py-2 text-copy-14">
              <Mono>{m.route}</Mono>
              <span className="truncate text-label-12 text-muted">→ {m.model}</span>
            </li>
          ))}
        </ul>
        <p className="text-label-12 text-muted">{t("A route whose name is taken is skipped.", "同名路由已存在时会跳过。")}</p>
      </div>
    </FormModal>
  );
}

function YourModels({ editing, setEditing, onChange }: { editing: Model | null; setEditing: (m: Model | null) => void; onChange: () => void }) {
  const t = useT();
  const models = useLoad(() => listAll<Model>("/weir/v1/admin/models", "models"), []);
  const unpriced = useLoad(() => api.get<{ targets: Unpriced[] }>("/weir/v1/admin/models/unpriced").then((r) => r.targets ?? []), []);
  const reload = () => {
    models.reload();
    unpriced.reload();
    onChange();
  };
  const columns: Column<Model>[] = [
    { head: t("Model", "模型"), cell: (m) => <Mono>{m.name}</Mono> },
    { head: t("Input / M", "输入 / 百万"), align: "right", cell: (m) => money(rate(m, "input_tokens")) },
    { head: t("Output / M", "输出 / 百万"), align: "right", cell: (m) => money(rate(m, "output_tokens")) },
    { head: t("Cache read / M", "缓存读取 / 百万"), align: "right", cell: (m) => money(rate(m, "cache_read_tokens")) },
    { head: t("Context", "上下文"), align: "right", cell: (m) => (m.context_window ? count(m.context_window) : "—") },
    { head: t("Max output", "最大输出"), align: "right", cell: (m) => (m.max_output_tokens ? count(m.max_output_tokens) : "—") },
    {
      head: "",
      align: "right",
      cell: (m) => (
        <div className="flex justify-end gap-1.5">
          <Button small onClick={() => setEditing(m)} icon={Pencil}>
            {t("Edit", "编辑")}
          </Button>
          <Confirm
            text={t(`Remove ${m.name}'s settings? Its price falls back to the catalog.`, `移除 ${m.name} 的设置？价格将回落到公共目录。`)}
            onConfirm={async () => {
              await api.del(`/weir/v1/admin/models/${enc(m.name)}`);
              reload();
            }}
          >
            {(open) => (
              <Button small tone="danger" onClick={open} icon={Trash2}>
                {t("Remove", "移除")}
              </Button>
            )}
          </Confirm>
        </div>
      ),
    },
  ];
  const unpricedColumns: Column<Unpriced>[] = [
    { head: t("Route", "路由"), cell: (u) => <Mono>{u.route}</Mono> },
    { head: t("Provider model", "供应商模型"), cell: (u) => <Mono>{`${u.provider}/${u.model}`}</Mono> },
    { head: "", cell: (u) => (u.fallback ? <Badge tone="warning">{t("fallback price", "使用兜底价格")}</Badge> : <Badge tone="danger">{t("refused under budgets", "有预算时会被拒绝")}</Badge>) },
    {
      head: "",
      align: "right",
      cell: (u) => (
        <Button small tone="primary" onClick={() => setEditing({ name: u.model })}>
          {t("Set price", "设置价格")}
        </Button>
      ),
    },
  ];
  return (
    <>
      <div className="mb-4 flex justify-end">
        <Button tone="primary" onClick={() => setEditing({ name: "" })} icon={Plus}>
          {t("Add model", "添加模型")}
        </Button>
      </div>
      <ErrorNote error={models.error ?? unpriced.error} />
      {(unpriced.data?.length ?? 0) > 0 && (
        <Card title={t("Routed models without a price", "被路由但未定价的模型")} className="mb-4">
          <Table rows={unpriced.data!} columns={unpricedColumns} rowKey={(u) => `${u.route}/${u.provider}/${u.model}`} />
        </Card>
      )}
      <Card>
        <Table rows={models.data ?? []} loading={models.loading} columns={columns} rowKey={(m) => m.name} empty={t("No model settings of your own; prices come from the built-in presets and the catalogs.", "还没有自定义模型设置，价格来自内置预设和公共目录。")} />
      </Card>
      <ModelEditor model={editing} onClose={() => setEditing(null)} onSaved={reload} />
    </>
  );
}

function ModelEditor({ model, onClose, onSaved }: { model: Model | null; onClose: () => void; onSaved: () => void }) {
  const t = useT();
  const [name, setName] = useState("");
  const [rates, setRates] = useState<Record<string, string>>({});
  const [context, setContext] = useState("");
  const [maxOut, setMaxOut] = useState("");
  const [advanced, setAdvanced] = useState(false);
  const json = useJSON({});
  const [last, setLast] = useState<Model | null>(null);
  if (model !== last) {
    setLast(model);
    if (model) {
      setName(model.name);
      setRates(Object.fromEntries(meters.map((m) => [m, rate(model, m) ?? ""])));
      setContext(model.context_window ? String(model.context_window) : "");
      setMaxOut(model.max_output_tokens ? String(model.max_output_tokens) : "");
      json.reset({ price: model.price ?? { rates: {} }, context_window: model.context_window ?? 0, max_output_tokens: model.max_output_tokens ?? 0 });
      setAdvanced(false);
    }
  }
  const existing = !!model?.updated_at;
  return (
    <FormModal
      wide
      title={existing ? t(`Edit ${model?.name}`, `编辑 ${model?.name}`) : t("Model settings", "模型设置")}
      open={model !== null}
      onClose={onClose}
      onSubmit={async () => {
        let body: unknown;
        if (advanced) body = json.parse();
        else {
          const r = Object.fromEntries(Object.entries(rates).filter(([, v]) => v !== ""));
          const old = (model?.price as Record<string, unknown> | undefined) ?? {};
          body = {
            price: Object.keys(r).length || Object.keys(old).length ? { ...old, rates: r } : undefined,
            context_window: context ? Number(context) : 0,
            max_output_tokens: maxOut ? Number(maxOut) : 0,
          };
        }
        await api.put(`/weir/v1/admin/models/${enc(name)}`, body);
        onSaved();
      }}
    >
      <Field label={t("Model", "模型")} hint={t("The upstream model name, or preset/model to price one provider's model only.", "上游模型名；写成 preset/model 可只为某个供应商的模型定价。")}>
        <Input value={name} disabled={existing} required onChange={(e) => setName(e.target.value)} />
      </Field>
      {advanced ? (
        <TextArea tall spellCheck={false} value={json.text} onChange={(e) => json.setText(e.target.value)} />
      ) : (
        <>
          <div className="grid gap-4 sm:grid-cols-3">
            {meters.map((m) => (
              <Field key={m} label={m}>
                <Input inputMode="decimal" value={rates[m] ?? ""} placeholder="0" onChange={(e) => setRates({ ...rates, [m]: e.target.value })} />
              </Field>
            ))}
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t("Context window", "上下文窗口")}>
              <NumberInput min={0} value={context} onValueChange={(n) => setContext(n === null ? "" : String(n))} />
            </Field>
            <Field label={t("Max output tokens", "最大输出 token")}>
              <NumberInput min={0} value={maxOut} onValueChange={(n) => setMaxOut(n === null ? "" : String(n))} />
            </Field>
          </div>
        </>
      )}
      <div>
        <Button small tone="ghost" onClick={() => setAdvanced((a) => !a)}>
          {advanced ? t("Back to the form", "返回表单") : t("Tiers and service tiers as JSON", "阶梯价和服务等级（JSON）")}
        </Button>
      </div>
    </FormModal>
  );
}
