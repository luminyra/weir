import { DataTableColumnHeader } from "@luminyra/console/data-table/column-header";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { columns } from "@luminyra/console/lib/table";
import { RowMenu } from "@luminyra/console/row-menu";
import { Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Plus, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Labelled, ModelMark } from "@/components/brand";
import { api, enc, type Model } from "@/lib/api";
import { perMillion, tokens } from "@/lib/presets";
import { modelsQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";

import { rateOf } from "./model-editor";

interface Unpriced {
  route: string;
  provider: string;
  model: string;
  fallback: boolean;
  // partial says that the price lacks a rate requests are billed by.
  partial?: boolean;
  // refused is what an application that charges its users is refused.
  refused?: "" | "all" | "web_search" | "plain_text" | "plain_audio" | "image_edit";
}

function PriceGap({ of: u }: { of: Unpriced }) {
  const { t } = useTranslation();
  const some = u.refused && u.refused !== "all" ? u.refused : undefined;
  return (
    <div className="flex flex-wrap gap-1">
      {u.partial ? <Badge variant="warning">{t("models.partialPrice")}</Badge> : u.fallback ? <Badge variant="warning">{t("models.fallbackPrice")}</Badge> : !some && <Badge variant="destructive">{t("models.refusedUnderBudgets")}</Badge>}
      {some && <Badge variant="outline">{t(`models.noPriceFor.${some}`)}</Badge>}
    </div>
  );
}

// YourModels lists the models with settings of your own, and the routed
// models weir has no full price for.
export function YourModels({ onEdit }: { onEdit: (m: Model) => void }) {
  const { t } = useTranslation();
  const models = useQuery(modelsQuery);
  const unpriced = useQuery({ queryKey: qk.modelsUnpriced(), queryFn: () => api.get<{ targets: Unpriced[] }>("/weir/v1/admin/models/unpriced").then((r) => r.targets ?? []) });

  const col = columns<Model>();
  const rate = (meter: string, title: string, className?: string) =>
    col.accessor((m) => Number(rateOf(m, meter) ?? -1), { id: meter, header: ({ column }) => <DataTableColumnHeader column={column} title={title} />, meta: { align: "right", className }, cell: ({ row }) => { const r = rateOf(row.original, meter); return perMillion(r === undefined || r === "" ? undefined : Number(r)); } });
  const cols = col.columns([
    col.accessor("name", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.model")} />, cell: ({ getValue }) => <Link to="/models/$name" params={{ name: getValue() }} className="group/brand inline-flex items-center gap-3 font-medium text-link hover:underline"><ModelMark model={getValue()} size="sm" tile className="group-hover/brand:scale-110" />{getValue()}</Link> }),
    rate("input_tokens", t("models.inputPerM")),
    rate("output_tokens", t("models.outputPerM")),
    rate("cache_read_tokens", t("models.cacheReadPerM"), "@max-[52rem]/table:hidden"),
    col.accessor((m) => m.context_window ?? 0, {
      id: "context",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("models.context")} />,
      meta: { align: "right" },
      cell: ({ getValue }) => (getValue() ? tokens(getValue()) : "—"),
    }),
    col.accessor((m) => m.max_output_tokens ?? 0, {
      id: "maxOutput",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("models.maxOutput")} />,
      meta: { align: "right", className: "@max-[52rem]/table:hidden" },
      cell: ({ getValue }) => (getValue() ? tokens(getValue()) : "—"),
    }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: m } }) => (
        <div className="flex justify-end gap-1.5">
          <RowMenu name={m.name} onEdit={() => onEdit(m)} danger={{ label: t("common.remove"), icon: <Trash2 />, confirm: t("models.removeConfirm", { name: m.name }), confirmLabel: t("common.remove"), onSelect: () => api.del(`/weir/v1/admin/models/${enc(m.name)}`) }} />
        </div>
      ),
    }),
  ]);

  const ucol = columns<Unpriced>();
  const unpricedCols = ucol.columns([
    ucol.accessor("route", { header: t("common.route"), cell: ({ getValue }) => <span>{getValue()}</span> }),
    ucol.display({ id: "target", header: t("routes.providerModel"), cell: ({ row: { original: u } }) => <Labelled mark={<ModelMark model={u.model} provider={u.provider} size="xs" />}>{`${u.provider}/${u.model}`}</Labelled> }),
    ucol.display({ id: "effect", header: t("common.state"), cell: ({ row: { original: u } }) => <PriceGap of={u} /> }),
    ucol.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: u } }) => (
        <Button size="sm" onClick={() => onEdit({ name: u.model })}>
          {t("models.setPrice")}
        </Button>
      ),
    }),
  ]);

  return (
    <div className="flex flex-col gap-4">
      <ErrorAlert error={models.error ?? unpriced.error} />
      {(unpriced.data?.length ?? 0) > 0 && (
        <Section flush title={t("models.unpricedTitle")} description={t("models.unpricedHint")}>
            <DataTable columns={unpricedCols} rowId={(u) => `${u.route}/${u.provider}/${u.model}`} data={unpriced.data} />
          </Section>
      )}
      <Card className="py-0">
        <DataTable columns={cols} rowId={(m) => m.name} data={models.data} loading={models.isPending} search={t("common.search")} empty={t("models.noneOfYours")} sorting={[{ id: "name", desc: false }]}
          toolbar={
            <Button size="sm" onClick={() => onEdit({ name: "" })}>
              <Plus />
              {t("models.add")}
            </Button>
          }
        />
      </Card>
    </div>
  );
}
