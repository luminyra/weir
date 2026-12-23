import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { useTranslation } from "react-i18next";

import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { PageHeader } from "@/components/page-header";
import { TrafficCell, useTraffic } from "@/components/traffic";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import type { Route, Target } from "@/lib/api";
import { routesQuery } from "@/lib/queries";
import { Labelled, ModelMark } from "@/components/brand";

import { RouteEditor } from "./route-editor";

const describe = (x: Target) => (x.route ? `→ ${x.route}` : `${x.provider} / ${x.model}`);

// Routes lists the model names clients ask for.
export function Routes() {
  const { t } = useTranslation();
  const list = useQuery(routesQuery);
  const traffic = useTraffic("route");
  const col = columns<Route>();
  const cols = col.columns([
    col.accessor("name", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("routes.modelName")} />,
      cell: ({ getValue }) => (
        <Link to="/routes/$name" params={{ name: getValue() }} className="group/brand inline-flex items-center gap-3 font-medium text-link hover:underline">
          <ModelMark model={getValue()} size="sm" tile className="group-hover/brand:scale-110" />
          <span className="whitespace-nowrap">{getValue()}</span>
        </Link>
      ),
    }),
    col.accessor("kind", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("routes.kind")} />, meta: { className: "@max-3xl/table:hidden" }, cell: ({ getValue }) => <span className="text-muted-foreground">{getValue()}</span> }),
    col.accessor("strategy", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("routes.strategy")} />, meta: { className: "@max-[52rem]/table:hidden" }, cell: ({ getValue }) => <span>{getValue()}</span> }),
    col.accessor((r) => r.targets.map(describe).join(", "), {
      id: "targets",
      header: t("routes.targets"),
      cell: ({ row: { original: r } }) => (
        <span className="flex flex-wrap items-center gap-x-3 gap-y-1 text-muted-foreground">
          {r.targets.slice(0, 3).map((x, i) => (
            <Labelled key={i} mark={x.route ? undefined : <ModelMark model={x.model} provider={x.provider} size="xs" />}>
              {describe(x)}
            </Labelled>
          ))}
          {r.targets.length > 3 ? <span>{`+${r.targets.length - 3}`}</span> : null}
        </span>
      ),
    }),
    col.accessor((r) => traffic.of(r.name).requests, {
      id: "traffic",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("traffic.last14")} />,
      cell: ({ row }) => <TrafficCell {...traffic.of(row.original.name)} />,
      meta: { align: "right" },
    }),
  ]);
  return (
    <>
      <PageHeader
        title={t("nav.pages.routes")}
        description={t("routes.description")}
        actions={
          <RouteEditor
            trigger={
              <Button>
                <Plus />
                {t("routes.add")}
              </Button>
            }
          />
        }
      />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(r) => r.id} data={list.data} loading={list.isPending} search={t("common.search")} empty={t("routes.empty")} sorting={[{ id: "name", desc: false }]} />
      </Card>
    </>
  );
}
