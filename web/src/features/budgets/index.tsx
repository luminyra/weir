import { zodResolver } from "@hookform/resolvers/zod";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Gauge, Pencil, PiggyBank, Plus, Trash2, TriangleAlert, X } from "lucide-react";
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
import { percent } from "@/lib/format";
import { appsQuery, budgetsQuery, keysQuery, membersQuery, projectsQuery } from "@/lib/queries";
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
          <Button size="sm" variant="outline" onClick={() => edit(b)}>
            <Pencil />
            {t("common.edit")}
          </Button>
          <ConfirmDialog
            trigger={
              <Button size="sm" variant="destructive">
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
        <DataTable columns={cols} rowId={(b) => b.subject} data={list.data} loading={list.isPending} search={t("common.search")} empty={t("budgets.empty")} />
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
    kind: z.enum(kinds),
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
  if (!b) return { fresh: true, kind: "member", who: "", limits: [{ window: "month", duration: "", max: "" }] };
  const kind = kindOf(b.subject);
  return {
    fresh: false,
    kind: (kinds as readonly string[]).includes(kind) ? (kind as Kind) : "member",
    who: b.subject.split(":")[1] ?? "",
    limits: b.limits.map((l) => (isWindow(l.window) ? { window: l.window, duration: "", max: l.max } : { window: custom, duration: l.window, max: l.max })),
  };
}

// BudgetEditor sets the limits of a budget, or of a new one's subject.
function BudgetEditor({ form, budget, onClose }: { form: ReturnType<typeof useForm<Values, unknown, z.output<typeof schema>>>; budget: Budget | "new" | null; onClose: () => void }) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const isNew = budget === "new";
  const kind = useWatch({ control: form.control, name: "kind" });
  const limits = useFieldArray({ control: form.control, name: "limits" });
  // The subjects a new budget can be for, of the chosen kind.
  const subjects = useQuery({
    queryKey: ["budget-subjects", kind],
    enabled: isNew,
    queryFn: async () => {
      switch (kind) {
        case "member":
          return (await queryClient.ensureQueryData(membersQuery)).map((m) => ({ value: m.id, label: m.name }));
        case "key":
          return (await queryClient.ensureQueryData(keysQuery())).filter((k) => !k.revoked_at).map((k) => ({ value: k.id, label: `${k.name || k.id} (${k.id})` }));
        case "application":
          return (await queryClient.ensureQueryData(appsQuery)).map((a) => ({ value: a.id, label: a.name }));
        case "project":
          return (await queryClient.ensureQueryData(projectsQuery)).map((p) => ({ value: p.id, label: p.name }));
      }
    },
  });
  return (
    <FormDialog
      form={form}
      open={budget !== null}
      onOpenChange={(next) => !next && onClose()}
      title={budget && budget !== "new" ? t("budgets.of", { name: nameOf(budget) }) : t("budgets.set")}
      onSubmit={(v) => {
        const subject = budget && budget !== "new" ? budget.subject : `${v.kind}:${v.who}`;
        return api.put(`/weir/v1/admin/budgets/${enc(subject)}`, { limits: v.limits.filter((l) => l.max !== "").map((l) => ({ window: l.window === custom ? l.duration : l.window, max: l.max })) });
      }}
    >
      {isNew && (
        <div className="grid gap-4 sm:grid-cols-[9rem_1fr]">
          <FormField control={form.control} name="kind" label={t("budgets.forA")}>
            {(field) => (
              <SelectDropdown
                id={field.id}
                value={field.value}
                onChange={(v) => {
                  field.onChange(v);
                  form.setValue("who", "");
                }}
                items={kinds.map((k) => ({ value: k, label: t(`budgets.kinds.${k}`) }))}
              />
            )}
          </FormField>
          <FormField control={form.control} name="who" label={t("budgets.which")}>
            {(field) => <ComboboxDropdown id={field.id} aria-invalid={field["aria-invalid"]} placeholder={t("budgets.choose")} value={field.value} onChange={field.onChange} items={subjects.data ?? []} />}
          </FormField>
        </div>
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
