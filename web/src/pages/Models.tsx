import { Pencil, Plus, Trash2 } from "lucide-react";
import { useState } from "react";

import { api, enc, type Model } from "../lib/api";
import { count, money } from "../lib/format";
import { useT } from "../lib/lang";
import { listAll, useLoad } from "../lib/use";
import { Badge, Button, Card, type Column, Confirm, ErrorNote, Field, FormModal, Input, Mono, NumberInput, PageHeader, Table, TextArea, useJSON } from "../ui/kit";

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

export function Models() {
  const t = useT();
  const models = useLoad(() => listAll<Model>("/weir/v1/admin/models", "models"), []);
  const unpriced = useLoad(() => api.get<{ targets: Unpriced[] }>("/weir/v1/admin/models/unpriced").then((r) => r.targets ?? []), []);
  const [editing, setEditing] = useState<Model | null>(null);
  const reload = () => {
    models.reload();
    unpriced.reload();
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
      <PageHeader
        title={t("Models & prices", "模型与价格")}
        description={t("Your own prices and limits win over the synced catalogs. Rates are USD per million.", "这里设置的价格和上限优先于同步的公共目录。单价为每百万 token 的美元价格。")}
        actions={
          <Button tone="primary" onClick={() => setEditing({ name: "" })} icon={Plus}>
            {t("Add model", "添加模型")}
          </Button>
        }
      />
      <ErrorNote error={models.error ?? unpriced.error} />
      {(unpriced.data?.length ?? 0) > 0 && (
        <Card title={t("Routed models without a price", "被路由但未定价的模型")} className="mb-4">
          <Table rows={unpriced.data!} columns={unpricedColumns} rowKey={(u) => `${u.route}/${u.provider}/${u.model}`} />
        </Card>
      )}
      <Card>
        <Table rows={models.data ?? []} loading={models.loading} columns={columns} rowKey={(m) => m.name} empty={t("No model settings of your own; prices come from the catalogs.", "还没有自定义模型设置，价格来自公共目录。")} />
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
