import { type PaginationState, type RowData, type SortingState, useTable } from "@tanstack/react-table";
import { Inbox, Search } from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import { type ReactNode, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { cn } from "cn";

import { type Columns, features } from "@/components/data-table/features";
import { DataTablePagination } from "@/components/data-table/pagination";
import { ease, FadeIn } from "@/components/motion";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia } from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

// Cursor is a list the API pages with a cursor, such as the usage log: one
// page of the table is one page of the API, read when the table reaches it.
export interface Cursor<T> {
  pages: T[][];
  hasMore: boolean;
  loading: boolean;
  load: () => unknown;
}

interface DataTableProps<T extends RowData> {
  columns: Columns<T>;
  rowId: (row: T) => string;
  data?: T[];
  cursor?: Cursor<T>;
  loading?: boolean;
  empty?: ReactNode;
  // search puts a box above the table that filters across its columns.
  search?: string;
  toolbar?: ReactNode;
  sorting?: SortingState;
  pageSize?: number;
  // selectable rows get a checkbox; bulk renders the actions for the
  // chosen rows in a bar over the table, with a way to clear the choice.
  selectable?: (row: T) => boolean;
  bulk?: (rows: T[], clear: () => void) => ReactNode;
}

const MotionRow = motion.create(TableRow);

// DataTable is shadcn's data table over TanStack Table: rows sort by a
// column's header, filter by the search box and page in the footer. While
// loading with nothing to show yet it shows placeholder rows.
export function DataTable<T extends RowData>({ columns, rowId, data, cursor, loading, empty, search, toolbar, sorting = [], pageSize = 20, selectable, bulk }: DataTableProps<T>) {
  const { t } = useTranslation();
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [pagination, setPagination] = useState<PaginationState>({ pageIndex: 0, pageSize });
  // Columns may read more than their row, such as the names in another
  // list or the language, so the table takes the rows afresh on every
  // render rather than keep the values it read before.
  const source = cursor ? (cursor.pages[pagination.pageIndex] ?? []) : (data ?? []);
  const rows = useMemo(() => [...source], [source, columns]);
  const table = useTable({
    features,
    columns,
    data: rows,
    getRowId: rowId,
    initialState: { sorting },
    state: { pagination },
    onPaginationChange: setPagination,
    globalFilterFn: "includesString",
    // Fresh rows on each render would otherwise send the table back to
    // its first page; the search does that below, and a page past the end
    // goes back to the last one.
    autoResetPageIndex: false,
    ...(cursor ? { manualPagination: true, pageCount: cursor.pages.length + (cursor.hasMore ? 1 : 0) } : {}),
  });
  const pages = table.getPageCount();
  if (!cursor && pagination.pageIndex > 0 && pagination.pageIndex >= pages) setPagination({ ...pagination, pageIndex: Math.max(0, pages - 1) });
  const unread = !!cursor && pagination.pageIndex >= cursor.pages.length;
  useEffect(() => {
    if (unread && cursor.hasMore && !cursor.loading) cursor.load();
  }, [unread, cursor]);

  const shown = table.getRowModel().rows;
  const selecting = !!bulk;
  // The choice keeps only rows that are still there and still choosable.
  const chosen = selecting ? rows.filter((r) => picked.has(rowId(r)) && (!selectable || selectable(r))) : [];
  const pageIds = shown.map((r) => r.original).filter((r) => !selectable || selectable(r)).map(rowId);
  const allOnPage = pageIds.length > 0 && pageIds.every((id) => picked.has(id));
  const toggle = (ids: string[], on: boolean) =>
    setPicked((prev) => {
      const next = new Set(prev);
      for (const id of ids) {
        if (on) next.add(id);
        else next.delete(id);
      }
      return next;
    });
  const clear = () => setPicked(new Set());
  const waiting = (loading || unread) && rows.length === 0;
  return (
    <div className="flex flex-col">
      {chosen.length > 0 && (
        <div className="flex flex-wrap items-center gap-2 border-y bg-brand-wash/50 px-6 py-2.5 text-sm" role="toolbar" aria-label={t("table.bulk")}>
          <span className="font-medium">{t("table.selected", { count: chosen.length })}</span>
          <Button size="sm" variant="quiet" onClick={clear}>
            {t("table.clear")}
          </Button>
          <div className="ml-auto flex flex-wrap items-center gap-1.5">{bulk?.(chosen, clear)}</div>
        </div>
      )}
      {(search || toolbar) && chosen.length === 0 && (
        <div className="flex flex-wrap items-center gap-2 px-6 py-4">
          {search && (
            <InputGroup className="h-8 w-full sm:w-64">
              <InputGroupAddon>
                <Search />
              </InputGroupAddon>
              <InputGroupInput
                aria-label={search}
                placeholder={search}
                value={String(table.state.globalFilter ?? "")}
                onChange={(e) => {
                  table.setGlobalFilter(e.target.value);
                  table.setPageIndex(0);
                }}
              />
            </InputGroup>
          )}
          {toolbar}
        </div>
      )}
      {waiting ? (
        <div className="flex flex-col divide-y" role="status" aria-label={t("common.loading")}>
          {Array.from({ length: 4 }, (_, r) => (
            <div key={r} className="flex items-center gap-6 px-6 py-3.5">
              {Array.from({ length: Math.min(columns.length, 5) }, (_, c) => (
                <Skeleton key={c} className={cn("h-3.5", c === 0 ? "w-32" : "flex-1")} />
              ))}
            </div>
          ))}
        </div>
      ) : shown.length === 0 ? (
        <FadeIn>
          <Empty className="py-10">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <Inbox />
              </EmptyMedia>
              <EmptyDescription>{rows.length > 0 ? t("common.noMatches") : (empty ?? t("common.nothingHere"))}</EmptyDescription>
            </EmptyHeader>
          </Empty>
        </FadeIn>
      ) : (
        <FadeIn>
          <Table>
            <TableHeader>
              {table.getHeaderGroups().map((group) => (
                <TableRow key={group.id} className="border-y hover:bg-transparent">
                  {selecting && (
                    <TableHead className="h-11 w-10 pr-0 pl-6">
                      <Checkbox aria-label={t("table.selectPage")} checked={allOnPage} indeterminate={!allOnPage && pageIds.some((id) => picked.has(id))} disabled={pageIds.length === 0} onCheckedChange={(on) => toggle(pageIds, !!on)} />
                    </TableHead>
                  )}
                  {group.headers.map((header) => (
                    <TableHead key={header.id} className={cn("h-11 px-3 text-xs font-medium text-muted-foreground first:pl-6 last:pr-6", header.column.columnDef.meta?.align === "right" && "text-right", header.column.columnDef.meta?.className)}>
                      {header.isPlaceholder ? null : <table.FlexRender header={header} />}
                    </TableHead>
                  ))}
                </TableRow>
              ))}
            </TableHeader>
            <TableBody>
              <AnimatePresence>
                {shown.map((row, i) => (
                  <MotionRow
                    key={row.id}
                    layout="position"
                    initial={{ opacity: 0, y: 6 }}
                    animate={{ opacity: 1, y: 0, transition: { duration: 0.35, ease, delay: Math.min(i, 12) * 0.025 } }}
                    exit={{ opacity: 0, transition: { duration: 0.12 } }}
                    transition={{ layout: { duration: 0.3, ease } }}
                    className="transition-colors duration-200"
                    data-state={picked.has(row.id) ? "selected" : undefined}>
                    {selecting && (
                      <TableCell className="w-10 pr-0 pl-6">
                        {(!selectable || selectable(row.original)) && <Checkbox aria-label={t("table.selectRow")} checked={picked.has(row.id)} onCheckedChange={(on) => toggle([row.id], !!on)} />}
                      </TableCell>
                    )}
                    {row.getAllCells().map((cell) => {
                      const meta = cell.column.columnDef.meta;
                      return (
                        <TableCell key={cell.id} className={cn("px-3 py-3 whitespace-normal first:pl-6 last:pr-6", meta?.align === "right" && "text-right tabular-nums", meta?.className)}>
                          <table.FlexRender cell={cell} />
                        </TableCell>
                      );
                    })}
                  </MotionRow>
                ))}
              </AnimatePresence>
            </TableBody>
          </Table>
        </FadeIn>
      )}
      <DataTablePagination table={table} more={cursor?.hasMore} />
    </div>
  );
}
