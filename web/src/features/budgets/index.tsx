import { zodResolver } from "@hookform/resolvers/zod";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, Gauge, Pencil, PiggyBank, Plus, Trash2, TriangleAlert, X } from "lucide-react";
import { useState } from "react";
import { type Control, useFieldArray, useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ComboboxDropdown } from "@/components/combobox-dropdown";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { SelectDropdown } from "@/components/select-dropdown";
import { Figure, Figures } from "@/components/section";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { api, type Budget, enc } from "@/lib/api";
import { runAll } from "@/lib/bulk";
import { csv, download } from "@/lib/csv";
import { percent, toDay } from "@/lib/format";
import { appsQuery, budgetsQuery, keysQuery, membersQuery, projectsQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { decimal, required } from "@/lib/schemas";

import { isWindow, LimitMeter, spentOf, useWindowName, windows } from "./limits";

const kinds = ["member", "key", "application", "project"] as const;

type Kind = (typeof kinds)[number];

const kindOf = (subject: string) => subject.split(":")[0];
const nameOf = (b: Budget) => b.name ?? b.subject.split(":")[1];

// Budgets lists the spending limits of members, keys, applications and
// projects.
export function Budgets() {
  const { t } = useTranslation();
  const windowName = useWindowName();
  const list = useQuery(budgetsQuery);
  const [editing, setEditing] = useState<Budget | "new" | null>(null);
  const [deleting, setDeleting] = useState<Budget[] | null>(null);
  const exportCSV = () =>
    download(
      `weir-budgets-${toDay(new Date())}.csv`,
      csv(["subject", "name", "window", "max_usd", "spent_usd", "reserved_usd"], (list.data ?? []).flatMap((b) => b.limits.map((l) => [b.subject, nameOf(b), l.window, l.max, l.spent ?? "0", l.reserved ?? "0"]))),
    );
  const form = useForm({ resolver: zodResolver(schema), defaultValues: budgetValues() });
  const edit = (b: Budget | "new") => {
    form.reset(budgetValues(b === "new" ? undefined : b));
    setEditing(b);
  };
  const kindName = (k: string) => ((kinds as readonly string[]).includes(k) ? t(`budgets.kinds.${k as Kind}`) : k);

  const col = columns<Budget>();
  const cols = col.columns([
    col.accessor(nameOf, {
      id: "who",
      header: t("budgets.who"),
      cell: ({ row: { original: b } }) => (
        <span className="flex items-center gap-2">
          <span className="text-muted-foreground">{kindName(kindOf(b.subject))}</span>
          <span className="font-medium">{nameOf(b)}</span>
        </span>
      ),
    }),
    col.display({
      id: "limits",
      header: t("budgets.limits"),
      meta: { className: "w-1/2" },
      cell: ({ row: { original: b } }) => (
        <div className="flex flex-col gap-2 py-1">
          {b.limits.map((l) => (
            <LimitMeter key={l.window} limit={l} label={windowName(l.window)} />
          ))}
        </div>
      ),
    }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: b } }) => (
        <div className="flex justify-end gap-1.5">
          <Button size="sm" variant="quiet" onClick={() => edit(b)}>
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
            description={t("budgets.removeConfirm")}
            confirmLabel={t("common.remove")}
            onConfirm={() => api.del(`/weir/v1/admin/budgets/${enc(b.subject)}`)}
          />
        </div>
      ),
    }),
  ]);

  const limits = (list.data ?? []).flatMap((b) => b.limits.map((l) => ({ name: nameOf(b), window: l.window, used: spentOf(l), max: Number(l.max) })));
  const near = limits.filter((l) => l.max > 0 && l.used / l.max >= 0.8).length;
  const fullest = limits.filter((l) => l.max > 0).sort((a, b) => b.used / b.max - a.used / a.max)[0];
  return (
    <>
      <PageHeader
        title={t("nav.pages.budgets")}
        description={t("budgets.description")}
        actions={
          <Button onClick={() => edit("new")}>
            <Plus data-icon="inline-start" />
            {t("budgets.set")}
          </Button>
        }
      />
      <ErrorAlert error={list.error} className="mb-4" />
      {(list.data?.length ?? 0) > 0 && (
        <Figures className="mb-6 lg:grid-cols-3">
          <Figure icon={PiggyBank} label={t("nav.pages.budgets")} value={list.data?.length ?? 0} sub={t("budgets.limitCount", { count: limits.length })} />
          <Figure icon={TriangleAlert} label={t("budgets.near")} value={near} tone={near > 0 ? "alert" : undefined} sub={t("budgets.nearNote")} />
          <Figure icon={Gauge} label={t("budgets.fullest")} value={fullest ? percent(fullest.used, fullest.max) : "—"} sub={fullest ? `${fullest.name}, ${windowName(fullest.window)}` : undefined} />
        </Figures>
      )}
      <Card className="py-0">
        <DataTable columns={cols} rowId={(b) => b.subject} data={list.data} loading={list.isPending} search={t("common.search")} empty={t("budgets.empty")} toolbar={<Button size="sm" variant="quiet" className="ml-auto" onClick={exportCSV}><Download />{t("common.export")}</Button>} bulk={(items, clear) => (
          <Button size="sm" variant="destructive" onClick={() => { setDeleting(items); clear(); }}>
            <Trash2 />
            {t("common.delete")}
          </Button>
        )} />
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(next) => !next && setDeleting(null)}
        description={t("bulk.deleteBudgets", { count: deleting?.length ?? 0 })}
        confirmLabel={t("common.delete")}
        onConfirm={() => runAll(deleting ?? [], (b) => api.del(`/weir/v1/admin/budgets/${enc(b.subject)}`))}
      />
      </Card>
      <BudgetEditor form={form} budget={editing} onClose={() => setEditing(null)} />
    </>
  );
}

const custom = "custom";

const schema = z
  .object({
    // fresh is a new budget, which names its subject.
    fresh: z.boolean(),
    // who is a new budget's subject, kind:id, picked from one list.
    who: z.string(),
    limits: z.array(z.object({ window: z.string(), duration: z.string().trim(), max: decimal })),
  })
  .superRefine((v, ctx) => {
    const who = required.safeParse(v.who);
    if (v.fresh && !who.success) ctx.addIssue({ code: "custom", path: ["who"], message: who.error.issues[0].message });
    v.limits.forEach((l, i) => {
      if (l.window !== custom) return;
      const d = required.safeParse(l.duration);
      if (!d.success) ctx.addIssue({ code: "custom", path: ["limits", i, "duration"], message: d.error.issues[0].message });
    });
  });

type Values = z.input<typeof schema>;

function budgetValues(b?: Budget): Values {
  if (!b) return { fresh: true, who: "", limits: [{ window: "month", duration: "", max: "" }] };
  return {
    fresh: false,
    who: b.subject,
    limits: b.limits.map((l) => (isWindow(l.window) ? { window: l.window, duration: "", max: l.max } : { window: custom, duration: l.window, max: l.max })),
  };
}

// BudgetEditor sets the limits of a budget, or of a new one's subject.
function BudgetEditor({ form, budget, onClose }: { form: ReturnType<typeof useForm<Values, unknown, z.output<typeof schema>>>; budget: Budget | "new" | null; onClose: () => void }) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const isNew = budget === "new";
  const limits = useFieldArray({ control: form.control, name: "limits" });
  // Everything a new budget can be for, in one list: members, keys,
  // applications and projects, each marked with what it is. Those that
  // have a budget already are left out; they are edited from the table.
  const subjects = useQuery({
    queryKey: qk.budgetSubjects(),
    enabled: isNew,
    queryFn: async () => {
      const [members, keys, apps, projects, budgets] = await Promise.all([
        queryClient.ensureQueryData(membersQuery),
        queryClient.ensureQueryData(keysQuery()),
        queryClient.ensureQueryData(appsQuery),
        queryClient.ensureQueryData(projectsQuery),
        queryClient.ensureQueryData(budgetsQuery),
      ]);
      const taken = new Set(budgets.map((b) => b.subject));
      const kind = (k: Kind) => t(`budgets.kinds.${k}`);
      return [
        ...members.map((m) => ({ value: `member:${m.id}`, label: m.name, detail: kind("member") })),
        ...apps.map((a) => ({ value: `application:${a.id}`, label: a.name, detail: kind("application") })),
        ...projects.map((p) => ({ value: `project:${p.id}`, label: p.name, detail: kind("project") })),
        ...keys.filter((k) => !k.revoked_at).map((k) => ({ value: `key:${k.id}`, label: k.name || k.id, detail: kind("key") })),
      ].filter((o) => !taken.has(o.value));
    },
  });
  return (
    <FormDialog
      form={form}
      open={budget !== null}
      onOpenChange={(next) => !next && onClose()}
      title={budget && budget !== "new" ? t("budgets.of", { name: nameOf(budget) }) : t("budgets.set")}
      onSubmit={(v) => {
        const subject = budget && budget !== "new" ? budget.subject : v.who;
        return api.put(`/weir/v1/admin/budgets/${enc(subject)}`, { limits: v.limits.filter((l) => l.max !== "").map((l) => ({ window: l.window === custom ? l.duration : l.window, max: l.max })) });
      }}
    >
      {isNew && (
        <FormField control={form.control} name="who" label={t("budgets.forWho")} description={t("budgets.forWhoHint")}>
          {(field) => <ComboboxDropdown id={field.id} aria-invalid={field["aria-invalid"]} placeholder={t("budgets.searchWho")} value={field.value} onChange={field.onChange} items={subjects.data ?? []} />}
        </FormField>
      )}
      <FieldSet className="gap-2">
        <FieldLegend variant="label" className="mb-1">
          {t("budgets.limitsUSD")}
        </FieldLegend>
        {limits.fields.map((f, i) => (
          <LimitRow key={f.id} control={form.control} index={i} onRemove={() => limits.remove(i)} />
        ))}
        <div>
          <Button type="button" size="sm" variant="outline" onClick={() => limits.append({ window: "day", duration: "", max: "" })}>
            <Plus />
            {t("budgets.addLimit")}
          </Button>
        </div>
      </FieldSet>
    </FormDialog>
  );
}

// LimitRow is one limit of a budget: its window and its maximum.
function LimitRow({ control, index, onRemove }: { control: Control<Values, unknown, z.output<typeof schema>>; index: number; onRemove: () => void }) {
  const { t } = useTranslation();
  const windowName = useWindowName();
  const window = useWatch({ control, name: `limits.${index}.window` });
  return (
    <div className="grid grid-cols-[1fr_1fr_auto] items-start gap-2">
      <FormField control={control} name={`limits.${index}.window`}>
        {(field) => (
          <SelectDropdown id={field.id} aria-label={t("budgets.window")} value={field.value} onChange={field.onChange} items={[...windows.map((w) => ({ value: w, label: windowName(w) })), { value: custom, label: t("budgets.otherDuration") }]} />
        )}
      </FormField>
      <div className={window === custom ? "grid grid-cols-2 gap-2" : undefined}>
        {window === custom && (
          <FormField control={control} name={`limits.${index}.duration`}>
            {(field) => <Input {...field} aria-label={t("budgets.duration")} placeholder="12h" />}
          </FormField>
        )}
        <FormField control={control} name={`limits.${index}.max`}>
          {(field) => <Input {...field} aria-label={t("budgets.maximum")} inputMode="decimal" placeholder="100" />}
        </FormField>
      </div>
      <Button type="button" variant="ghost" size="icon" aria-label={t("budgets.removeLimit")} onClick={onRemove}>
        <X />
      </Button>
    </div>
  );
}
