import { ComboboxDropdown } from "@luminyra/console/combobox-dropdown";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@luminyra/console/ui/dialog";
import { Spinner } from "@luminyra/console/ui/spinner";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@luminyra/console/ui/tabs";
import { When } from "@luminyra/console/when";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { TagInput } from "@/components/tag-input";
import { api, enc, type MCPGrant, type MCPServer, type MCPTool, type MCPTools } from "@/lib/api";
import { splitList } from "@/lib/kv";
import { appsQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";

const path = "/weir/v1/admin/mcp-servers";

// ServerAccess shows the tools a server offers and grants them to
// applications.
export function ServerAccess({ server, on, onClose }: { server: MCPServer | null; on: boolean; onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const id = server?.id ?? "";
  const tools = useQuery({ queryKey: qk.mcpTools(id), queryFn: () => api.get<MCPTools>(`${path}/${enc(id)}/tools`), enabled: !!server });
  const refresh = useMutation({
    meta: { inline: true, invalidates: false },
    mutationFn: () => api.post<MCPTools>(`${path}/${enc(id)}/refresh`),
    onSuccess: (data) => client.setQueryData(qk.mcpTools(id), data),
  });
  return (
    <Dialog open={server !== null} onOpenChange={(next) => !next && onClose()}>
      <DialogContent className="max-h-[90svh] grid-rows-[auto_minmax(0,1fr)] sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>{t("mcp.accessTitle", { name: server?.name })}</DialogTitle>
          <DialogDescription>{t("mcp.accessHint", { name: server?.name })}</DialogDescription>
        </DialogHeader>
        <Tabs defaultValue="access" className="min-h-0">
          <TabsList>
            <TabsTrigger value="access">{t("mcp.access")}</TabsTrigger>
            <TabsTrigger value="tools">{t("mcp.tools")}{tools.data ? ` · ${tools.data.tools.length}` : ""}</TabsTrigger>
          </TabsList>
          <TabsContent value="access" className="min-h-0 overflow-y-auto p-1">
            {server && <Grants id={server.id} tools={tools.data?.tools ?? []} />}
          </TabsContent>
          <TabsContent value="tools" className="grid min-h-0 content-start gap-3 overflow-y-auto p-1">
            <div className="flex flex-wrap items-center justify-between gap-2 text-sm text-muted-foreground">
              <span className="flex items-center gap-1.5">
                {tools.data?.read_at ? <>{t("mcp.readAt")} <When value={tools.data.read_at} ago /></> : t("mcp.notRead")}
                {tools.data?.protocol_version && <Badge variant="outline">MCP {tools.data.protocol_version}</Badge>}
              </span>
              <Button size="sm" variant="outline" disabled={!on || refresh.isPending} onClick={() => refresh.mutate()}>
                <RefreshCw className={refresh.isPending ? "animate-spin" : undefined} />
                {t("mcp.read")}
              </Button>
            </div>
            <ErrorAlert error={tools.error ?? refresh.error} />
            {tools.data?.error && <ErrorAlert error={new Error(tools.data.error)} />}
            <ul className="divide-y">
              {tools.data?.tools.map((tool) => <Tool key={tool.name} tool={tool} />)}
              {tools.data?.skipped?.map((s, i) => (
                <li key={`${s.name}-${i}`} className="grid gap-0.5 py-2.5 text-sm">
                  <span className="flex items-center gap-2">
                    <span className="truncate font-mono text-[13px]">{s.name}</span>
                    <Badge variant="warning">{t("mcp.skipped")}</Badge>
                  </span>
                  <span className="text-xs text-muted-foreground">{s.reason}</span>
                </li>
              ))}
            </ul>
          </TabsContent>
        </Tabs>
      </DialogContent>
    </Dialog>
  );
}

function Tool({ tool }: { tool: MCPTool }) {
  const { t } = useTranslation();
  const { readOnlyHint, destructiveHint } = tool.annotations;
  return (
    <li className="grid gap-0.5 py-2.5 text-sm">
      <span className="flex flex-wrap items-center gap-2">
        <span className="font-mono text-[13px] break-all">{tool.name}</span>
        {tool.title && <span className="text-muted-foreground">{tool.title}</span>}
        {readOnlyHint && <Badge variant="success">{t("mcp.readOnly")}</Badge>}
        {!readOnlyHint && destructiveHint && <Badge variant="warning">{t("mcp.destructive")}</Badge>}
      </span>
      {tool.description && <span className="line-clamp-3 text-xs text-muted-foreground">{tool.description}</span>}
    </li>
  );
}

// Grants lists the applications that may use the server, each with its
// tools, and lets in another.
function Grants({ id, tools }: { id: string; tools: MCPTool[] }) {
  const { t } = useTranslation();
  const apps = useQuery(appsQuery);
  const grants = useQuery({ queryKey: qk.mcpGrants(id), queryFn: () => api.get<{ grants: MCPGrant[] }>(`${path}/${enc(id)}/grants`) });
  const [app, setApp] = useState("");
  const list = grants.data?.grants ?? [];
  const name = (a: string) => apps.data?.find((x) => x.id === a)?.name ?? a;
  const free = (apps.data ?? []).filter((a) => !list.some((g) => g.application_id === a.id));
  return (
    <div className="grid gap-4">
      <ErrorAlert error={grants.error ?? apps.error} />
      {grants.data && list.length === 0 && <p className="text-sm text-muted-foreground">{t("mcp.noAccess")}</p>}
      {list.map((g) => (
        <GrantRow key={`${g.application_id}-${g.updated_at}`} id={id} application={g.application_id} name={name(g.application_id)} granted={g.tools} tools={tools} />
      ))}
      <div className="grid gap-3 border-t pt-4">
        <ComboboxDropdown aria-label={t("mcp.letIn")} placeholder={t("mcp.letIn")} items={free.map((a) => ({ value: a.id, label: a.name }))} value={app} onChange={setApp} />
        {app && <GrantRow key={app} id={id} application={app} name={name(app)} tools={tools} onDone={() => setApp("")} />}
      </div>
    </div>
  );
}

function GrantRow({ id, application, name, granted, tools, onDone }: { id: string; application: string; name: string; granted?: string[]; tools: MCPTool[]; onDone?: () => void }) {
  const { t } = useTranslation();
  const before = (granted ?? []).join(", ");
  const [value, setValue] = useState(before);
  const at = `${path}/${enc(id)}/grants/${enc(application)}`;
  const save = useMutation({ meta: { inline: true }, mutationFn: () => api.put(at, { tools: splitList(value) }), onSuccess: onDone });
  const revoke = useMutation({ meta: { inline: true }, mutationFn: () => api.del(at) });
  const all = splitList(value).includes("*");
  return (
    <div className="grid gap-2 rounded-md border p-4" role="group" aria-label={name}>
      <div className="flex min-h-8 items-center justify-between gap-2">
        <span className="truncate text-sm font-medium">{name}</span>
        <span className="flex gap-1.5">
          {granted && (
            <Button size="sm" variant="quietDanger" disabled={revoke.isPending} onClick={() => revoke.mutate()}>
              {t("mcp.revoke")}
            </Button>
          )}
          {value !== before && (
            <Button size="sm" disabled={!splitList(value).length || save.isPending} onClick={() => save.mutate()}>
              {save.isPending && <Spinner />}
              {t("common.save")}
            </Button>
          )}
        </span>
      </div>
      <TagInput
        value={value}
        // "*" stands alone: it replaces the names, and a name replaces it.
        onChange={(v) => setValue(splitList(v).includes("*") && !all ? "*" : splitList(v).filter((x) => x !== "*" || splitList(v).length === 1).join(", "))}
        placeholder={t("mcp.toolNames")}
        suggestions={all ? [] : [{ value: "*", label: t("mcp.allTools") }, ...tools.map((x) => ({ value: x.name }))]}
        mono
      />
      <ErrorAlert error={save.error ?? revoke.error} />
    </div>
  );
}
