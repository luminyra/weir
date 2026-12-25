import { zodResolver } from "@hookform/resolvers/zod";
import { DataTableColumnHeader } from "@luminyra/console/data-table/column-header";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { RowMenu } from "@luminyra/console/row-menu";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { Checkbox } from "@luminyra/console/ui/checkbox";
import { Field, FieldLabel, FieldLegend, FieldSet } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Label } from "@luminyra/console/ui/label";
import { Spinner } from "@luminyra/console/ui/spinner";
import { Switch } from "@luminyra/console/ui/switch";
import { Hint } from "@luminyra/console/when";
import { useMutation, useQuery } from "@tanstack/react-query";
import { cn } from "cn";
import { Plus, Send, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { useLabel } from "@/hooks/use-label";
import { type Alert, api, enc } from "@/lib/api";
import { alertsQuery } from "@/lib/queries";
import { required } from "@/lib/schemas";

const events = ["budget.threshold", "credential.disabled", "credential.recovered", "credential.spend_capped", "credential.out_of_credit", "provider.disabled", "provider.recovered", "provider.quota_low", "provider.balance_low", "proxy.down", "proxy.recovered", "key.expiring", "catalog.changed"] as const;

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
    col.accessor("format", { header: t("alerts.format"), meta: { className: "@max-[52rem]/table:hidden" }, cell: ({ getValue }) => <span>{getValue()}</span> }),
    col.accessor((a) => a.url.replace(/(\?|#).*/, "…"), { id: "url", header: "URL", meta: { className: "w-[40%] max-w-0 @max-xl/table:hidden" }, cell: ({ getValue }) => <code className="block truncate font-mono text-[13px]" title={getValue()}>{getValue()}</code> }),
    col.display({ id: "events", header: t("alerts.events"), meta: { className: "w-[25%] max-w-0 @max-[52rem]/table:hidden" }, cell: ({ row }) => <EventNames events={row.original.events ?? []} /> }),
    col.display({ id: "state", header: t("common.state"), cell: ({ row: { original: a } }) => <EnabledToggle alert={a} /> }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: a } }) => (
        <div className="flex items-center justify-end gap-1.5">
          <SendTest alert={a} />
          <RowMenu name={a.name} onEdit={() => edit(a)} danger={{ label: t("common.delete"), icon: <Trash2 />, confirm: t("alerts.deleteConfirm", { name: a.name }), onSelect: () => api.del(`/weir/v1/admin/alerts/${enc(a.id)}`) }} />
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
      <Card className="py-0">
        <DataTable error={list.error} columns={cols} rowId={(a) => a.id} data={list.data} loading={list.isPending} empty={t("alerts.empty")} />
      </Card>
      <AlertEditor form={form} alert={editing} onClose={() => setEditing(null)} />
    </>
  );
}

// EventNames names the events an endpoint is sent, none meaning all, with
// their codes in the hint.
function EventNames({ events }: { events: string[] }) {
  const { t } = useTranslation();
  const label = useLabel();
  const name = (ev: string) => label("alerts.eventNames", ev);
  return (
    <Hint content={events.map((ev) => (name(ev) === ev ? ev : `${name(ev)} ${ev}`)).join("\n")}>
      <span className="line-clamp-2 whitespace-normal text-muted-foreground">{events.map(name).join(t("overview.and")) || t("alerts.all")}</span>
    </Hint>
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
      {outcome && <span title={outcome} className={cn("line-clamp-3 max-w-56 text-right text-xs", test.data?.ok ? "text-success" : "text-destructive")}>{outcome}</span>}
      <Button size="sm" variant="outline" disabled={test.isPending} onClick={() => test.mutate()}>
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
