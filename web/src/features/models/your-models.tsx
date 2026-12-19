import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { api, enc, type Model } from "@/lib/api";
import { modelsQuery } from "@/lib/queries";
import { perMillion, tokens } from "@/lib/presets";
import { qk } from "@/lib/query-keys";
import { Labelled, ModelMark } from "@/components/brand";

import { rateOf } from "./model-editor";

interface Unpriced {
  route: string;
  provider: string;
  model: string;
  fallback: boolean;
}

// YourModels lists the models with settings of your own, and the routed
// models weir has no price for.
export function YourModels({ onEdit }: { onEdit: (m: Model) => void }) {
  const { t } = useTranslation();
  const models = useQuery(modelsQuery);
  const unpriced = useQuery({ queryKey: qk.modelsUnpriced(), queryFn: () => api.get<{ targets: Unpriced[] }>("/weir/v1/admin/models/unpriced").then((r) => r.targets ?? []) });

  const col = columns<Model>();
  const rate = (meter: string, title: string) =>
    col.accessor((m) => Number(rateOf(m, meter) ?? -1), { id: meter, header: ({ column }) => <DataTableColumnHeader column={column} title={title} />, meta: { align: "right" }, cell: ({ row }) => { const r = rateOf(row.original, meter); return perMillion(r === undefined || r === "" ? undefined : Number(r)); } });
  const cols = col.columns([
    col.accessor("name", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.model")} />, cell: ({ getValue }) => <Link to="/models/$name" params={{ name: getValue() }} className="group/brand inline-flex items-center gap-3 font-medium text-link hover:underline"><ModelMark model={getValue()} size="sm" tile className="group-hover/brand:scale-110" />{getValue()}</Link> }),
    rate("input_tokens", t("models.inputPerM")),
    rate("output_tokens", t("models.outputPerM")),
    rate("cache_read_tokens", t("models.cacheReadPerM")),
    col.accessor((m) => m.context_window ?? 0, {
      id: "context",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("models.context")} />,
      meta: { align: "right" },
      cell: ({ getValue }) => (getValue() ? tokens(getValue()) : "—"),
    }),
    col.accessor((m) => m.max_output_tokens ?? 0, {
      id: "maxOutput",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("models.maxOutput")} />,
      meta: { align: "right" },
      cell: ({ getValue }) => (getValue() ? tokens(getValue()) : "—"),
    }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: m } }) => (
        <div className="flex justify-end gap-1.5">
          <Button size="sm" variant="quiet" onClick={() => onEdit(m)}>
            <Pencil />
            {t("common.edit")}
          </Button>
          <ConfirmDialog
            trigger={
              <Button size="sm" variant="quietDanger">
                <Trash2 />
                {t("common.remove")}
              </Button>
            }
            description={t("models.removeConfirm", { name: m.name })}
            confirmLabel={t("common.remove")}
            onConfirm={() => api.del(`/weir/v1/admin/models/${enc(m.name)}`)}
          />
        </div>
      ),
    }),
  ]);

  const ucol = columns<Unpriced>();
  const unpricedCols = ucol.columns([
    ucol.accessor("route", { header: t("common.route"), cell: ({ getValue }) => <span>{getValue()}</span> }),
    ucol.display({ id: "target", header: t("routes.providerModel"), cell: ({ row: { original: u } }) => <Labelled mark={<ModelMark model={u.model} provider={u.provider} size="xs" />}>{`${u.provider}/${u.model}`}</Labelled> }),
    ucol.display({ id: "effect", cell: ({ row: { original: u } }) => (u.fallback ? <Badge variant="warning">{t("models.fallbackPrice")}</Badge> : <Badge variant="destructive">{t("models.refusedUnderBudgets")}</Badge>) }),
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
        <Card className="pb-0">
          <CardHeader>
            <CardTitle>{t("models.unpricedTitle")}</CardTitle>
          </CardHeader>
          <div className="border-t">
            <DataTable columns={unpricedCols} rowId={(u) => `${u.route}/${u.provider}/${u.model}`} data={unpriced.data} />
          </div>
        </Card>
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
