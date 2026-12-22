import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import i18next from "i18next";
import { FlaskConical, Pencil, Plus, Trash2, X } from "lucide-react";
import { useState } from "react";
import { type Control, useFieldArray, useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { SelectDropdown } from "@/components/select-dropdown";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { FieldDescription, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { api, enc, type SafetyFinding, type SafetyPolicy } from "@/lib/api";
import { actions, detectors, lines, strictest } from "@/lib/policy";
import { policiesQuery } from "@/lib/queries";
import { required } from "@/lib/schemas";

const path = "/weir/v1/admin/safety-policies";
const tones = { log: "secondary", mask: "warning", block: "destructive" } as const;

// Safety lists the content policies, which applications and routes use.
export function Safety() {
  const { t } = useTranslation();
  const list = useQuery(policiesQuery);
  const [editing, setEditing] = useState<SafetyPolicy | "new" | null>(null);
  const [trying, setTrying] = useState<SafetyPolicy | null>(null);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: values() });
  const edit = (p: SafetyPolicy | "new") => {
    form.reset(values(p === "new" ? undefined : p));
    setEditing(p);
  };
  const col = columns<SafetyPolicy>();
  const cols = col.columns([
    col.accessor("name", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />,
      cell: ({ row: { original: p } }) => (
        <span className="flex max-w-64 flex-col">
          <span className="truncate font-medium">{p.name}</span>
          {p.description && <span className="truncate text-xs text-muted-foreground">{p.description}</span>}
        </span>
      ),
    }),
    col.display({ id: "checks", header: t("safety.checks"), cell: ({ row: { original: p } }) => [p.check_request && t("safety.requests"), p.check_response && t("safety.responses")].filter(Boolean).join(", ") || t("common.none") }),
    col.display({
      id: "rules",
      header: t("safety.rules"),
      cell: ({ row: { original: p } }) => (
        <span className="flex max-w-96 flex-wrap gap-1.5">
          {p.word_lists.map((l) => (
            <Badge key={`w-${l.name}`} variant="outline" title={t(`safety.actions.${l.action}`)}>
              {l.name} · {t("safety.wordCount", { count: l.words.length })}
            </Badge>
          ))}
          {detectors
            .filter((d) => p.detectors[d])
            .map((d) => (
              <Badge key={d} variant="outline" title={t(`safety.actions.${p.detectors[d]!}`)}>
                {t(`safety.detectors.${d}`)}
              </Badge>
            ))}
          {p.moderation && <Badge variant="outline">{t("safety.moderation")}</Badge>}
        </span>
      ),
    }),
    col.display({
      id: "action",
      header: t("safety.strictest"),
      cell: ({ row: { original: p } }) => {
        const a = p.moderation === "block" ? "block" : (strictest(p) ?? p.moderation);
        return a ? <Badge variant={tones[a]}>{t(`safety.actions.${a}`)}</Badge> : "—";
      },
    }),
    col.display({ id: "state", header: t("common.state"), cell: ({ row: { original: p } }) => <EnabledToggle policy={p} /> }),
    col.display({
      id: "buttons",
      meta: { align: "right" },
      cell: ({ row: { original: p } }) => (
        <div className="flex items-center justify-end gap-1.5">
          <Button size="sm" variant="outline" onClick={() => setTrying(p)}>
            <FlaskConical />
            {t("safety.try")}
          </Button>
          <Button size="sm" variant="quiet" onClick={() => edit(p)}>
            <Pencil />
            {t("common.edit")}
          </Button>
          <ConfirmDialog
            trigger={
              <Button size="sm" variant="quietDanger">
                <Trash2 />
                {t("common.delete")}
              </Button>
            }
            description={t("safety.deleteConfirm", { name: p.name })}
            onConfirm={() => api.del(`${path}/${enc(p.id)}`)}
          />
        </div>
      ),
    }),
  ]);
  return (
    <>
      <PageHeader
        title={t("nav.pages.safety")}
        description={t("safety.description")}
        actions={
          <Button onClick={() => edit("new")}>
            <Plus />
            {t("safety.add")}
          </Button>
        }
      />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(p) => p.id} data={list.data} loading={list.isPending} empty={t("safety.empty")} />
      </Card>
      <PolicyEditor form={form} policy={editing} onClose={() => setEditing(null)} />
      <TryPolicy key={trying?.id} policy={trying} onClose={() => setTrying(null)} />
    </>
  );
}

// EnabledToggle turns a policy on or off in place.
function EnabledToggle({ policy }: { policy: SafetyPolicy }) {
  const { t } = useTranslation();
  const toggle = useMutation({ mutationFn: (on: boolean) => api.patch(`${path}/${enc(policy.id)}`, { disabled: !on }) });
  const on = toggle.isPending ? !!toggle.variables : !policy.disabled;
  return (
    <div className="flex items-center gap-2">
      <Switch checked={on} disabled={toggle.isPending} onCheckedChange={(next) => toggle.mutate(next)} aria-label={t(on ? "safety.disable" : "safety.enable", { name: policy.name })} />
      {on ? <Badge variant="success">{t("common.on")}</Badge> : <Badge variant="secondary">{t("common.off")}</Badge>}
    </div>
  );
}

// TryPolicy shows what a policy does with a text. weir records nothing.
function TryPolicy({ policy, onClose }: { policy: SafetyPolicy | null; onClose: () => void }) {
  const { t } = useTranslation();
  const [text, setText] = useState("");
  const run = useMutation({
    meta: { inline: true, invalidates: false },
    mutationFn: () => api.post<{ blocked: boolean; text: string; findings: SafetyFinding[] }>(`${path}/${enc(policy!.id)}/test`, { text }),
  });
  return (
    <Dialog open={policy !== null} onOpenChange={(next) => !next && onClose()}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{t("safety.tryTitle", { name: policy?.name })}</DialogTitle>
          <DialogDescription>{t("safety.tryHint")}</DialogDescription>
        </DialogHeader>
        <Textarea aria-label={t("safety.text")} placeholder={t("safety.text")} rows={5} value={text} onChange={(e) => setText(e.target.value)} />
        <div>
          <Button disabled={!text || run.isPending} onClick={() => run.mutate()}>
            {run.isPending ? <Spinner /> : <FlaskConical />}
            {t("safety.try")}
          </Button>
        </div>
        <ErrorAlert error={run.error} />
        {run.data && (
          <div className="grid gap-3 text-sm" aria-live="polite">
            <div className="flex flex-wrap gap-1.5">
              {run.data.findings.length === 0 && <Badge variant="success">{t("safety.nothingFound")}</Badge>}
              <Findings items={run.data.findings} />
            </div>
            {run.data.blocked ? <p className="text-destructive">{t("safety.blocked")}</p> : <pre className="max-h-40 overflow-auto rounded-md bg-muted p-3 font-mono text-xs whitespace-pre-wrap">{run.data.text}</pre>}
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

function Findings({ items }: { items: SafetyFinding[] }) {
  const { t } = useTranslation();
  return items.map((f) => (
    <Badge key={`${f.rule}-${f.action}`} variant={f.action === "skipped" ? "warning" : tones[f.action]}>
      {ruleName(f.rule)} · {t(`safety.actions.${f.action}`)} × {f.count}
    </Badge>
  ));
}

// ruleName names a finding's rule: a detector, a word list, or moderation.
function ruleName(rule: string): string {
  if (rule.startsWith("words:")) return rule.slice("words:".length);
  if (rule === "moderation") return i18next.t("safety.moderation");
  const d = detectors.find((x) => x === rule);
  return d ? i18next.t(`safety.detectors.${d}`) : rule;
}

const action = z.enum(actions);
const words = z.string().transform(lines);

const schema = z.object({
  name: required,
  description: z.string().trim(),
  check_request: z.boolean(),
  check_response: z.boolean(),
  word_lists: z.array(z.object({ name: required, action, words: words.refine((w) => w.length > 0, { error: () => i18next.t("forms.required") }), allow: words, whole_words: z.boolean() })),
  detectors: z.object({ email: z.string(), phone: z.string(), china_id: z.string(), bank_card: z.string(), api_key: z.string() }),
  moderation: z.string(),
});

type Values = z.input<typeof schema>;

function values(p?: SafetyPolicy): Values {
  const of = (d: string) => p?.detectors[d] ?? "";
  return {
    name: p?.name ?? "",
    description: p?.description ?? "",
    check_request: p?.check_request ?? true,
    check_response: p?.check_response ?? true,
    word_lists: (p?.word_lists ?? []).map((l) => ({ name: l.name, action: l.action, words: l.words.join("\n"), allow: (l.allow ?? []).join("\n"), whole_words: !!l.whole_words })),
    detectors: { email: of("email"), phone: of("phone"), china_id: of("china_id"), bank_card: of("bank_card"), api_key: of("api_key") },
    moderation: p?.moderation ?? "",
  };
}

type Form = ReturnType<typeof useForm<Values, unknown, z.output<typeof schema>>>;

// PolicyEditor adds a content policy or edits one.
function PolicyEditor({ form, policy, onClose }: { form: Form; policy: SafetyPolicy | "new" | null; onClose: () => void }) {
  const { t } = useTranslation();
  const lists = useFieldArray({ control: form.control, name: "word_lists" });
  const actionItems = [{ value: "", label: t("common.off") }, ...actions.map((a) => ({ value: a, label: t(`safety.actions.${a}`) }))];
  return (
    <FormDialog
      form={form}
      open={policy !== null}
      onOpenChange={(next) => !next && onClose()}
      wide
      title={policy === "new" ? t("safety.add") : t("safety.edit")}
      onSubmit={(v) => {
        const body = {
          ...v,
          word_lists: v.word_lists.map((l) => ({ ...l, allow: l.allow.length ? l.allow : undefined, whole_words: l.whole_words || undefined })),
          detectors: Object.fromEntries(Object.entries(v.detectors).filter(([, a]) => a)),
        };
        return policy && policy !== "new" ? api.patch(`${path}/${enc(policy.id)}`, body) : api.post(path, body);
      }}
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField control={form.control} name="name" label={t("common.name")}>
          {(field) => <Input {...field} />}
        </FormField>
        <FormField control={form.control} name="description" label={t("common.description")}>
          {(field) => <Input {...field} />}
        </FormField>
      </div>
      <div className="flex flex-wrap gap-x-8 gap-y-3">
        <Toggle control={form.control} name="check_request" label={t("safety.checkRequest")} />
        <Toggle control={form.control} name="check_response" label={t("safety.checkResponse")} />
      </div>
      <FieldSet className="gap-3">
        <FieldLegend variant="label" className="mb-0">
          {t("safety.detectorsLegend")}
        </FieldLegend>
        <FieldDescription>{t("safety.detectorsHint")}</FieldDescription>
        <div className="grid gap-4 sm:grid-cols-3">
          {detectors.map((d) => (
            <FormField key={d} control={form.control} name={`detectors.${d}`} label={t(`safety.detectors.${d}`)}>
              {(field) => <SelectDropdown id={field.id} items={actionItems} value={field.value} onChange={field.onChange} />}
            </FormField>
          ))}
        </div>
      </FieldSet>
      <FieldSet className="gap-3">
        <FieldLegend variant="label" className="mb-0">
          {t("safety.wordLists")}
        </FieldLegend>
        <FieldDescription>{t("safety.wordListsHint")}</FieldDescription>
        {lists.fields.map((f, i) => (
          <div key={f.id} className="grid gap-4 rounded-md border p-4">
            <div className="grid grid-cols-[1fr_10rem_2.5rem] items-start gap-2 max-sm:grid-cols-[1fr_2.5rem]">
              <FormField control={form.control} name={`word_lists.${i}.name`}>
                {(field) => <Input {...field} aria-label={t("safety.listName")} placeholder={t("safety.listName")} />}
              </FormField>
              <FormField control={form.control} name={`word_lists.${i}.action`} className="max-sm:order-last max-sm:col-span-2">
                {(field) => <SelectDropdown id={field.id} aria-label={t("safety.action")} items={actionItems.slice(1)} value={field.value} onChange={field.onChange} />}
              </FormField>
              <Button type="button" variant="ghost" size="icon" aria-label={t("safety.removeList")} onClick={() => lists.remove(i)}>
                <X />
              </Button>
            </div>
            <div className="grid gap-4 sm:grid-cols-2">
              <FormField control={form.control} name={`word_lists.${i}.words`} label={t("safety.words")}>
                {(field) => <Textarea {...field} rows={4} className="max-h-60" />}
              </FormField>
              <FormField control={form.control} name={`word_lists.${i}.allow`} label={t("safety.allow")}>
                {(field) => <Textarea {...field} rows={4} className="max-h-60" />}
              </FormField>
            </div>
            <Toggle control={form.control} name={`word_lists.${i}.whole_words`} label={t("safety.wholeWords")} />
          </div>
        ))}
        <div>
          <Button type="button" size="sm" variant="outline" onClick={() => lists.append({ name: "", action: "block", words: "", allow: "", whole_words: false })}>
            <Plus />
            {t("safety.addList")}
          </Button>
        </div>
      </FieldSet>
      <FormField control={form.control} name="moderation" label={t("safety.moderation")} description={t("safety.moderationHint")}>
        {(field) => <SelectDropdown id={field.id} items={actionItems.filter((a) => a.value !== "mask")} value={field.value} onChange={field.onChange} />}
      </FormField>
    </FormDialog>
  );
}

function Toggle({ control, name, label }: { control: Control<Values, unknown, z.output<typeof schema>>; name: "check_request" | "check_response" | `word_lists.${number}.whole_words`; label: string }) {
  return (
    <FormField control={control} name={name}>
      {(field) => (
        <div className="flex items-center gap-2">
          <Switch id={field.id} checked={field.value} onCheckedChange={field.onChange} />
          <Label htmlFor={field.id}>{label}</Label>
        </div>
      )}
    </FormField>
  );
}
