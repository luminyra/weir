import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import i18next from "i18next";
import { Pencil, PlugZap, Plus, Trash2, TriangleAlert, Wrench } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Advanced } from "@/components/advanced";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { CopyButton } from "@/components/copy-button";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { KVEditor } from "@/components/kv-editor";
import { PageHeader } from "@/components/page-header";
import { Segmented } from "@/components/segmented";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { ServerAccess } from "@/features/mcp/access";
import { CallLog } from "@/features/mcp/calls";
import { api, enc, type MCPServer, mcpEndpoint } from "@/lib/api";
import { fromRows, type KV } from "@/lib/kv";
import { moved, serverBody, serverName } from "@/lib/mcp";
import { mcpServersQuery, statusQuery } from "@/lib/queries";
import { required, whole } from "@/lib/schemas";

export const path = "/weir/v1/admin/mcp-servers";

// MCP lists the MCP servers whose tools weir offers, who may use them, and
// the calls.
export function MCP() {
  const { t } = useTranslation();
  const status = useQuery(statusQuery);
  const list = useQuery(mcpServersQuery);
  const [editing, setEditing] = useState<MCPServer | "new" | null>(null);
  const [opened, setOpened] = useState<MCPServer | null>(null);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: values() });
  const edit = (s: MCPServer | "new") => {
    form.reset(values(s === "new" ? undefined : s));
    setEditing(s);
  };
  const col = columns<MCPServer>();
  const cols = col.columns([
    col.accessor("name", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />,
      cell: ({ row: { original: s } }) => (
        <span className="flex max-w-56 flex-col">
          <span className="truncate font-medium">{s.name}</span>
          {s.description && <span className="truncate text-xs text-muted-foreground">{s.description}</span>}
        </span>
      ),
    }),
    col.accessor("url", {
      header: t("mcp.url"),
      cell: ({ row: { original: s } }) => (
        <span className="flex max-w-80 flex-col">
          <span className="truncate font-mono text-[13px]" title={s.url}>{s.url}</span>
          <span className="truncate text-xs text-muted-foreground">{[s.has_token && t("mcp.token"), ...(s.header_names ?? [])].filter(Boolean).join(", ") || t("mcp.noCredentials")}</span>
        </span>
      ),
    }),
    col.display({
      id: "limits",
      header: t("mcp.limits"),
      cell: ({ row: { original: s } }) => (
        <span className="flex flex-wrap gap-1.5">
          <span>{s.rpm ? t("mcp.rpmValue", { count: s.rpm }) : t("common.unlimited")}</span>
          {s.log_arguments && <Badge variant="warning">{t("mcp.logsArguments")}</Badge>}
        </span>
      ),
    }),
    col.display({ id: "state", header: t("common.state"), cell: ({ row: { original: s } }) => <EnabledToggle server={s} /> }),
    col.display({
      id: "buttons",
      meta: { align: "right" },
      cell: ({ row: { original: s } }) => (
        <div className="flex items-center justify-end gap-1.5">
          <Button size="sm" variant="outline" onClick={() => setOpened(s)}>
            <Wrench />
            {t("mcp.toolsAndAccess")}
          </Button>
          <Button size="sm" variant="quiet" onClick={() => edit(s)}>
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
            description={t("mcp.deleteConfirm", { name: s.name })}
            onConfirm={() => api.del(`${path}/${enc(s.id)}`)}
          />
        </div>
      ),
    }),
  ]);
  return (
    <>
      <PageHeader
        title={t("nav.pages.mcp")}
        description={t("mcp.description")}
        actions={
          <Button onClick={() => edit("new")}>
            <Plus />
            {t("mcp.add")}
          </Button>
        }
      />
      {status.data?.mcp === false ? (
        <Alert className="mb-4">
          <TriangleAlert />
          <AlertDescription>{t("mcp.off")}</AlertDescription>
        </Alert>
      ) : (
        <p className="mb-4 flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
          <PlugZap className="size-4" aria-hidden="true" />
          {t("mcp.endpoint")}
          <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-[13px] text-foreground">{mcpEndpoint()}</code>
          <CopyButton value={mcpEndpoint()} />
        </p>
      )}
      <ErrorAlert error={list.error} className="mb-4" />
      <Card className="py-0">
        <DataTable columns={cols} rowId={(s) => s.id} data={list.data} loading={list.isPending} empty={t("mcp.empty")} />
      </Card>
      <CallLog servers={list.data ?? []} />
      <ServerEditor form={form} server={editing} onClose={() => setEditing(null)} />
      <ServerAccess key={opened?.id} server={opened} on={status.data?.mcp !== false} onClose={() => setOpened(null)} />
    </>
  );
}

// EnabledToggle turns a server on or off in place.
function EnabledToggle({ server }: { server: MCPServer }) {
  const { t } = useTranslation();
  const toggle = useMutation({ mutationFn: (on: boolean) => api.patch(`${path}/${enc(server.id)}`, { enabled: on }) });
  const on = toggle.isPending ? !!toggle.variables : server.enabled;
  return (
    <div className="flex items-center gap-2">
      <Switch checked={on} disabled={toggle.isPending} onCheckedChange={(next) => toggle.mutate(next)} aria-label={t(on ? "mcp.disable" : "mcp.enable", { name: server.name })} />
      {on ? <Badge variant="success">{t("common.on")}</Badge> : <Badge variant="secondary">{t("common.off")}</Badge>}
    </div>
  );
}

const schema = z.object({
  name: z
    .string()
    .trim()
    .regex(serverName, { error: () => i18next.t("mcp.nameInvalid") }),
  description: z.string().trim(),
  url: required.refine((v) => /^https?:\/\/[^/]/i.test(v), { error: () => i18next.t("mcp.urlInvalid") }),
  credentials: z.enum(["keep", "replace"]),
  token: z.string().trim(),
  headers: z.array(z.custom<KV>()).transform((rows) => fromRows(rows)),
  timeout: whole(600),
  max_result: whole(65536),
  rpm: whole(1000000),
  log_arguments: z.boolean(),
});

type Values = z.input<typeof schema>;

function values(s?: MCPServer): Values {
  const number = (n?: number) => (n ? String(n) : "");
  return {
    name: s?.name ?? "",
    description: s?.description ?? "",
    url: s?.url ?? "",
    credentials: s ? "keep" : "replace",
    token: "",
    headers: [],
    timeout: number(s && Math.ceil(s.timeout_ms / 1000)),
    max_result: number(s && Math.ceil(s.max_result_bytes / 1024)),
    rpm: number(s?.rpm),
    log_arguments: s?.log_arguments ?? false,
  };
}

type Form = ReturnType<typeof useForm<Values, unknown, z.output<typeof schema>>>;

// ServerEditor adds a server, which stays off until it is turned on, or
// edits one.
function ServerEditor({ form, server, onClose }: { form: Form; server: MCPServer | "new" | null; onClose: () => void }) {
  const { t } = useTranslation();
  const old = server && server !== "new" ? server : undefined;
  const [credentials, url] = form.watch(["credentials", "url"]);
  const elsewhere = moved(old, url) && credentials === "keep";
  const { errors } = form.formState;
  return (
    <FormDialog
      form={form}
      open={server !== null}
      onOpenChange={(next) => !next && onClose()}
      wide
      title={old ? t("mcp.edit") : t("mcp.add")}
      description={old ? undefined : t("mcp.addHint")}
      onSubmit={(v) => (old ? api.patch(`${path}/${enc(old.id)}`, serverBody(v, old)) : api.post(path, serverBody(v)))}
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField control={form.control} name="name" label={t("common.name")} description={t("mcp.nameHint")}>
          {(field) => <Input {...field} placeholder="docs" spellCheck={false} autoComplete="off" className="font-mono text-[13px]" />}
        </FormField>
        <FormField control={form.control} name="description" label={t("common.description")}>
          {(field) => <Input {...field} />}
        </FormField>
      </div>
      <FormField control={form.control} name="url" label={t("mcp.url")} description={t("mcp.urlHint")}>
        {(field) => <Input {...field} type="url" placeholder="https://mcp.example.com/mcp" spellCheck={false} autoComplete="off" className="font-mono text-[13px]" />}
      </FormField>
      <FieldSet className="gap-3">
        {old && (
          <FieldLegend variant="label" className="mb-0">
            {t("mcp.credentials")}
          </FieldLegend>
        )}
        {old && (
          <Segmented
            label={t("mcp.credentials")}
            value={credentials}
            onChange={(v) => form.setValue("credentials", v)}
            items={[
              { value: "keep", label: t("mcp.keep") },
              { value: "replace", label: t("mcp.replace") },
            ]}
          />
        )}
        {elsewhere && <p className="text-sm text-warning-foreground">{t("mcp.moved")}</p>}
        {credentials === "replace" && (
          <>
            {old && <p className="text-sm text-muted-foreground">{t("mcp.replaceHint")}</p>}
            <FormField control={form.control} name="token" label={t("mcp.token")} description={t("mcp.tokenHint")}>
              {(field) => <Input {...field} type="password" autoComplete="off" />}
            </FormField>
            <FormField control={form.control} name="headers" label={t("mcp.headers")}>
              {(field) => <KVEditor rows={field.value} onChange={field.onChange} keyLabel={t("rewrite.header")} valueLabel={t("rewrite.value")} keyPlaceholder="X-Api-Key" addLabel={t("rewrite.addHeader")} />}
            </FormField>
          </>
        )}
      </FieldSet>
      <Advanced invalid={!!(errors.timeout || errors.max_result || errors.rpm)} summary={t("common.defaultsOk")}>
        <div className="grid gap-4 sm:grid-cols-3">
          <FormField control={form.control} name="timeout" label={t("mcp.timeout")} description={t("mcp.defaultHint")}>
            {(field) => <Input {...field} inputMode="numeric" />}
          </FormField>
          <FormField control={form.control} name="max_result" label={t("mcp.maxResult")} description={t("mcp.defaultHint")}>
            {(field) => <Input {...field} inputMode="numeric" />}
          </FormField>
          <FormField control={form.control} name="rpm" label={t("mcp.rpm")} description={t("mcp.rpmHint")}>
            {(field) => <Input {...field} inputMode="numeric" />}
          </FormField>
        </div>
        <FormField control={form.control} name="log_arguments" description={t("mcp.logArgumentsHint")}>
          {(field) => (
            <div className="flex items-center gap-2">
              <Switch id={field.id} checked={field.value} onCheckedChange={field.onChange} />
              <Label htmlFor={field.id}>{t("mcp.logArguments")}</Label>
            </div>
          )}
        </FormField>
      </Advanced>
    </FormDialog>
  );
}
