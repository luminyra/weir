import { zodResolver } from "@hookform/resolvers/zod";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Activity, CircleDollarSign, Pencil, Route as RouteIcon, Timer } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";

import { type Row, TimeChart } from "@/components/charts/time-chart";
import { PageHeader } from "@/components/page-header";
import { chartHeight, Figure, Figures, Section } from "@/components/section";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { api, enc, type Model, type Price } from "@/lib/api";

interface CatalogModel {
  name: string;
  info?: { name?: string };
  price?: Price;
  context_window?: number;
  max_output_tokens?: number;
}
import { count, dayAfter, days, millis, money, utcDay } from "@/lib/format";
import { perMillion, rate, tokens } from "@/lib/presets";
import { modelsQuery, presetModelsQuery, routesQuery, usageQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { fromOf } from "@/lib/range";
import { ModelMark } from "@/components/brand";

import { ModelEditor, modelSchema, modelValues } from "./model-editor";

const page = getRouteApi("/admin/models/$name");
const span = 30;
const meters = ["input_tokens", "output_tokens", "cache_read_tokens", "cache_write_5m_tokens"] as const;

// ModelDetail is one upstream model: the price weir charges for it and
// where that price comes from, the routes that send to it, and its last
// thirty days of requests and cost.
export function ModelDetail() {
  const { t } = useTranslation();
  const { name } = page.useParams();
  const own = useQuery(modelsQuery);
  const known = useQuery(presetModelsQuery);
  const routes = useQuery(routesQuery);
  const from = fromOf(span);
  const to = utcDay(0);
  const usage = useQuery(usageQuery({ from, to: dayAfter(to), by: "model", split: "day" }));
  const [editing, setEditing] = useState<Model | null>(null);
  const form = useForm({ resolver: zodResolver(modelSchema), defaultValues: modelValues() });
  // The price, context and output limit weir uses for the model, whatever
  // it comes from: your own, a preset's or the synced catalogs'.
  const used = useQuery({ queryKey: qk.catalogModel(name), queryFn: () => api.get<CatalogModel>(`/weir/v1/admin/catalog/models/${enc(name)}`), retry: false });
  const mine = own.data?.find((m) => m.name === name);
  const builtIn = (known.data ?? []).filter((m) => m.model === name);
  const first = builtIn[0];
  const charged = (meter: string) => rate(used.data?.price, meter);
  const using = (routes.data ?? []).filter((r) => r.targets.some((x) => x.model === name));
  const rows = (usage.data?.rows ?? []).filter((r) => r.group === name);
  const perDay = new Map(rows.map((r) => [r.split ?? "", r]));
  const series: Row[] = days(from, to).map((x) => ({ x, requests: perDay.get(x)?.requests ?? 0 }));
  const requests = rows.reduce((n, r) => n + r.requests, 0);
  const cost = rows.reduce((n, r) => n + Number(r.cost), 0);
  const p50 = requests ? Math.round(rows.reduce((n, r) => n + r.duration_p50_ms * r.requests, 0) / requests) : 0;
  const edit = () => {
    const m = mine ?? { name };
    form.reset(modelValues(m));
    setEditing(m);
  };
  const context = used.data?.context_window;
  const priced = !!used.data?.price?.rates && Object.keys(used.data.price.rates).length > 0;
  return (
    <>
      <PageHeader
        title={name}
        icon={<ModelMark model={name} size="lg" tile />}
        description={used.isPending ? undefined : [used.data?.info?.name && used.data.info.name !== name ? used.data.info.name : "", mine ? t("models.ownPrice") : first ? t("models.fromPresets", { presets: builtIn.map((m) => m.preset).join(", ") }) : priced ? t("models.fromCatalog") : t("models.noPrice")].filter(Boolean).join(" · ")}
        actions={
          <Button variant={priced ? "outline" : "default"} onClick={edit}>
            <Pencil />
            {mine ? t("common.edit") : t("models.setPrice")}
          </Button>
        }
      />
      <Figures className="mb-6 lg:grid-cols-3">
        <Figure icon={Activity} loading={usage.isPending} label={t("common.requests")} value={count(requests)} sub={t("range.last", { count: span })} />
        <Figure icon={CircleDollarSign} loading={usage.isPending} label={t("common.cost")} value={money(cost)} />
        <Figure icon={Timer} loading={usage.isPending} label={t("overview.medianDuration")} value={p50 ? millis(p50) : "—"} />
      </Figures>
      <div className="grid gap-6 lg:grid-cols-12">
        <Section className="lg:col-span-7" title={t("overview.requestsPerDay")}>
          <TimeChart data={series} loading={usage.isPending} kind="bar" series={[{ key: "requests", label: t("common.requests"), color: "var(--flow)" }]} format={(v) => count(v)} height={chartHeight} empty={t("overview.noRequests")} />
        </Section>
        <Section className="lg:col-span-5" title={t("models.price")} description={t("models.perMillion")}>
          <dl className="grid grid-cols-[1fr_auto] gap-x-4 gap-y-3 text-sm">
            {meters.map((m) => (
              <div key={m} className="contents">
                <dt className="text-muted-foreground">{t(`models.meters.${m}`)}</dt>
                <dd className="text-right font-medium tabular-nums">{perMillion(charged(m))}</dd>
              </div>
            ))}
            <dt className="text-muted-foreground">{t("models.context")}</dt>
            <dd className="text-right tabular-nums">{context ? tokens(context) : "—"}</dd>
            <dt className="text-muted-foreground">{t("models.maxOutput")}</dt>
            <dd className="text-right tabular-nums">{used.data?.max_output_tokens ? tokens(used.data.max_output_tokens) : "—"}</dd>
          </dl>
          {mine && first && <p className="text-xs text-muted-foreground">{t("models.wins")}</p>}
        </Section>
        <Section className="lg:col-span-12" title={t("models.usedBy")}>
          {using.length === 0 ? (
            <p className="text-sm text-muted-foreground">{t("models.noRoutes")}</p>
          ) : (
            <div className="flex flex-wrap gap-2">
              {using.map((r) => (
                <Link key={r.id} to="/routes/$name" params={{ name: r.name }} className="inline-flex items-center gap-2 rounded-lg border px-3 py-2 text-sm outline-ring hover:bg-muted focus-visible:outline-2">
                  <RouteIcon className="size-4 text-muted-foreground" />
                  <span className="font-medium">{r.name}</span>
                  <Badge variant="outline">{r.targets.filter((x) => x.model === name).map((x) => x.provider).join(", ")}</Badge>
                </Link>
              ))}
            </div>
          )}
        </Section>
      </div>
      <ModelEditor form={form} model={editing} onClose={() => setEditing(null)} />
    </>
  );
}
