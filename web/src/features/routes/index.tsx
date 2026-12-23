import { DataTableColumnHeader } from "@luminyra/console/data-table/column-header";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FlowEmpty } from "@luminyra/console/flow-empty";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Labelled, ModelMark } from "@/components/brand";
import { TrafficCell, useTraffic } from "@/components/traffic";
import type { Route, Target } from "@/lib/api";
import { providersQuery, routesQuery } from "@/lib/queries";

import { RouteFlow } from "./route-flow";
import { RouteEditor } from "./route-editor";

const describe = (x: Target) => (x.route ? `→ ${x.route}` : `${x.provider} / ${x.model}`);

// Routes is where every model name clients ask for goes, as a flow and as a
// table.
export function Routes() {
  const { t } = useTranslation();
  const list = useQuery(routesQuery);
  const providers = useQuery(providersQuery);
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
      <ErrorAlert error={list.error} className="mb-5" />
      {list.isPending ? (
        <Skeleton className="h-[32rem] w-full rounded-xl" />
      ) : (
        list.data && (
          <Card className="gap-0 overflow-hidden py-0">
            {list.data.length ? (
              <RouteFlow routes={list.data} table={(kept) => <DataTable columns={cols} rowId={(r) => r.id} data={list.data.filter((r) => kept.has(`route:${r.name}`))} empty={t("routes.empty")} sorting={[{ id: "name", desc: false }]} />} />
            ) : (
              <FlowEmpty
                columns={[
                  { title: t("routes.flow.asked"), kind: "route" },
                  { title: t("routes.flow.models"), kind: "model" },
                  { title: t("nav.pages.providers"), kind: "provider" },
                ]}
                action={
                  providers.data?.length === 0 ? (
                    <Button size="sm" nativeButton={false} render={<Link to="/providers" search={{ create: 1 }} />}>
                      <Plus />
                      {t("overview.flow.next.provider")}
                    </Button>
                  ) : (
                    <RouteEditor
                      trigger={
                        <Button size="sm">
                          <Plus />
                          {t("routes.add")}
                        </Button>
                      }
                    />
                  )
                }
              >
                {t(providers.data?.length === 0 ? "routes.flow.emptyProviders" : "routes.flow.empty")}
              </FlowEmpty>
            )}
          </Card>
        )
      )}
    </>
  );
}
