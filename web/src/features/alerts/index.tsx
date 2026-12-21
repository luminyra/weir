import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Pencil, Plus, Send, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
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
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { type Alert, api, enc } from "@/lib/api";
import { alertsQuery } from "@/lib/queries";
import { required } from "@/lib/schemas";

const events = ["budget.threshold", "credential.disabled", "credential.recovered", "credential.spend_capped", "provider.disabled", "provider.recovered", "provider.quota_low", "provider.balance_low", "proxy.down", "proxy.recovered", "key.expiring", "catalog.changed"] as const;

const formats = ["standard", "feishu", "wecom", "dingtalk", "slack"];

// Alerts lists the webhooks weir calls when something needs an admin.
export function Alerts() {
  const { t } = useTranslation();
  const list = useQuery(alertsQuery);
  const [editing, setEditing] = useState<Alert | "new" | null>(null);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: alertValues() });
  const edit = (a: Alert | "new") => {
    form.reset(alertValues(a === "new" ? undefined : a));
    setEditing(a);
  };
  const col = columns<Alert>();
  const cols = col.columns([
    col.accessor("name", { header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />, cell: ({ getValue }) => <span className="font-medium whitespace-nowrap">{getValue()}</span> }),
    col.accessor("format", { header: t("alerts.format"), cell: ({ getValue }) => <span>{getValue()}</span> }),
    col.accessor((a) => a.url.replace(/(\?|#).*/, "…"), { id: "url", header: "URL", cell: ({ getValue }) => <code className="block max-w-80 truncate font-mono text-[13px]" title={getValue()}>{getValue()}</code> }),
    col.accessor((a) => (a.events?.length ? a.events.join(", ") : t("alerts.all")), { id: "events", header: t("alerts.events"), cell: ({ getValue }) => <span className="text-muted-foreground">{getValue()}</span> }),
    col.display({ id: "state", header: t("common.state"), cell: ({ row: { original: a } }) => <EnabledToggle alert={a} /> }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: a } }) => (
        <div className="flex items-center justify-end gap-1.5">
          <SendTest alert={a} />
          <Button size="sm" variant="quiet" onClick={() => edit(a)}>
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
            description={t("alerts.deleteConfirm", { name: a.name })}
            onConfirm={() => api.del(`/weir/v1/admin/alerts/${enc(a.id)}`)}
          />
        </div>
      ),
    }),
  ]);
  return (
    <>
      <PageHeader
        title={t("nav.pages.alerts")}
        description={t("alerts.description")}
        actions={
          <Button onClick={() => edit("new")}>
            <Plus />
            {t("alerts.add")}
          </Button>
        }
      />
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(a) => a.id} data={list.data} loading={list.isPending} empty={t("alerts.empty")} />
      </Card>
      <AlertEditor form={form} alert={editing} onClose={() => setEditing(null)} />
    </>
  );
}

// EnabledToggle turns an endpoint on or off in place.
function EnabledToggle({ alert }: { alert: Alert }) {
  const { t } = useTranslation();
  const toggle = useMutation({ mutationFn: (enabled: boolean) => api.patch(`/weir/v1/admin/alerts/${enc(alert.id)}`, { enabled }) });
  const on = toggle.isPending ? !!toggle.variables : alert.enabled;
  return (
    <div className="flex items-center gap-2">
      <Switch checked={on} disabled={toggle.isPending} onCheckedChange={(next) => toggle.mutate(next)} aria-label={t(on ? "alerts.disable" : "alerts.enable", { name: alert.name })} />
      {on ? <Badge variant="success">{t("common.on")}</Badge> : <Badge variant="secondary">{t("common.off")}</Badge>}
    </div>
  );
}

// SendTest sends an endpoint a test event and says how it went.
function SendTest({ alert }: { alert: Alert }) {
  const { t } = useTranslation();
  const test = useMutation({
    meta: { inline: true },
    mutationFn: () => api.post<{ ok: boolean; error?: string }>(`/weir/v1/admin/alerts/${enc(alert.id)}/test`),
  });
  const outcome = test.error ? test.error.message : test.data ? (test.data.ok ? t("alerts.delivered") : (test.data.error ?? t("common.failed"))) : "";
  return (
    <>
      {outcome && <span className={test.data?.ok ? "text-xs text-success" : "text-xs text-destructive"}>{outcome}</span>}
      <Button size="sm" variant="outline" disabled={test.isPending || !alert.enabled} title={alert.enabled ? undefined : t("alerts.enableToTest")} onClick={() => test.mutate()}>
        {test.isPending ? <Spinner /> : <Send />}
        {t("alerts.sendTest")}
      </Button>
    </>
  );
}

const schema = z.object({ name: required, url: z.url({ protocol: /^https?$/ }), format: z.string(), secret: z.string(), events: z.array(z.string()), enabled: z.boolean() });

type Values = z.input<typeof schema>;

const alertValues = (a?: Alert): Values => ({ name: a?.name ?? "", url: a?.url ?? "", format: a?.format ?? "standard", secret: "", events: a?.events ?? [], enabled: !!a?.enabled });

// AlertEditor adds an alert endpoint or edits one.
function AlertEditor({ form, alert, onClose }: { form: ReturnType<typeof useForm<Values, unknown, z.output<typeof schema>>>; alert: Alert | "new" | null; onClose: () => void }) {
  const { t } = useTranslation();
  const isNew = alert === "new";
  return (
    <FormDialog
      form={form}
      open={alert !== null}
      onOpenChange={(next) => !next && onClose()}
      title={isNew ? t("alerts.addTitle") : t("alerts.editTitle")}
      onSubmit={(v) => {
        const body: Record<string, unknown> = { name: v.name, url: v.url, format: v.format, events: v.events, enabled: v.enabled };
        if (v.secret) body.secret = v.secret;
        return alert && alert !== "new" ? api.patch(`/weir/v1/admin/alerts/${enc(alert.id)}`, body) : api.post("/weir/v1/admin/alerts", body);
      }}
    >
      <FormField control={form.control} name="name" label={t("common.name")}>
        {(field) => <Input {...field} placeholder="ops" />}
      </FormField>
      <FormField control={form.control} name="url" label="URL">
        {(field) => <Input {...field} type="url" placeholder="https://open.feishu.cn/open-apis/bot/v2/hook/…" />}
      </FormField>
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField control={form.control} name="format" label={t("alerts.format")}>
          {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={formats.map((f) => ({ value: f, label: f }))} />}
        </FormField>
        <FormField control={form.control} name="secret" label={t("alerts.secret")} description={isNew ? undefined : t("alerts.keepSecret")}>
          {(field) => <Input {...field} type="password" autoComplete="off" />}
        </FormField>
      </div>
      <FormField control={form.control} name="events">
        {(field) => (
          <FieldSet className="gap-2">
            <FieldLegend variant="label" className="mb-1">
              {t("alerts.eventsLegend")}
            </FieldLegend>
            <div className="grid gap-2 sm:grid-cols-2">
              {events.map((ev) => (
                <Field key={ev} orientation="horizontal">
                  <Checkbox id={`event-${ev}`} checked={field.value.includes(ev)} onCheckedChange={(on) => field.onChange(on ? [...field.value, ev] : field.value.filter((x) => x !== ev))} />
                  <FieldLabel htmlFor={`event-${ev}`} className="flex-wrap gap-x-2 gap-y-0 font-normal">
                    {t(`alerts.eventNames.${ev}`)}
                    <span className="font-mono text-xs text-muted-foreground">{ev}</span>
                  </FieldLabel>
                </Field>
              ))}
            </div>
          </FieldSet>
        )}
      </FormField>
      <FormField control={form.control} name="enabled" description={t("alerts.enabledHint")}>
        {(field) => (
          <div className="flex items-center gap-2">
            <Switch id={field.id} checked={field.value} onCheckedChange={field.onChange} />
            <Label htmlFor={field.id}>{t("alerts.enabled")}</Label>
          </div>
        )}
      </FormField>
    </FormDialog>
  );
}
