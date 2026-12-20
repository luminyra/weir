import { zodResolver } from "@hookform/resolvers/zod";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Activity, Network, Pencil, Plus, Server, Timer, Trash2 } from "lucide-react";
import { useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { StatusPill, type Tone } from "@/components/cells";
import { ConfirmDialog } from "@/components/confirm-dialog";
import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { PageHeader } from "@/components/page-header";
import { Figure, Figures } from "@/components/section";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { Hint } from "@/components/when";
import { api, enc, type Proxy, type ProxyCheck } from "@/lib/api";
import { relative } from "@/lib/format";
import { proxiesQuery } from "@/lib/queries";
import { required } from "@/lib/schemas";

// The schemes weir sends through, as the server takes them.
const schemes = ["http:", "https:", "socks5:", "socks5h:"];

// Proxies lists the upstream proxies providers choose from: their
// address, the providers that use each, and how the last test went.
export function Proxies() {
  const { t } = useTranslation();
  const list = useQuery(proxiesQuery);
  const [editing, setEditing] = useState<Proxy | "new" | null>(null);
  const all = list.data ?? [];
  const tested = all.filter((p) => p.state !== "unknown");
  const up = tested.filter((p) => p.state === "up");
  const down = all.filter((p) => p.state === "down");
  const latencies = up.map((p) => p.check?.latency_ms ?? 0).filter((n) => n > 0);
  const col = columns<Proxy>();
  const cols = col.columns([
    col.accessor("name", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />,
      cell: ({ row: { original: p } }) => (
        <span className="flex items-center gap-3">
          <Health proxy={p} />
          <span className="flex min-w-0 flex-col">
            <span className="font-medium">{p.name}</span>
            {p.description && <span className="truncate text-xs text-muted-foreground">{p.description}</span>}
          </span>
        </span>
      ),
    }),
    col.accessor("state", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("proxies.state")} />,
      cell: ({ row: { original: p } }) => <ProxyState proxy={p} />,
    }),
    col.accessor("url", {
      header: t("proxies.address"),
      cell: ({ row: { original: p } }) => (
        <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <Badge variant="outline" className="font-mono uppercase">{new URL(p.url).protocol.replace(":", "")}</Badge>
          <code className="font-mono text-[13px] whitespace-nowrap">{new URL(p.url).host}</code>
          {p.username && <span className="block max-w-32 truncate text-xs text-muted-foreground" title={p.username}>{t("proxies.as", { user: p.username })}</span>}
        </span>
      ),
    }),
    col.accessor((p) => p.providers.length, {
      id: "providers",
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("nav.pages.providers")} />,
      cell: ({ row: { original: p } }) =>
        p.providers.length === 0 ? (
          <span className="text-muted-foreground">{t("proxies.unused")}</span>
        ) : (
          <span className="flex flex-wrap gap-1.5">
            {p.providers.map((n) => (
              <Link key={n} to="/providers/$name" params={{ name: n }} className="text-link hover:underline">
                {n}
              </Link>
            ))}
          </span>
        ),
    }),
    col.display({ id: "check", meta: { wide: true }, header: t("proxies.lastTest"), cell: ({ row: { original: p } }) => <TestCell proxy={p} /> }),
    col.display({
      id: "actions",
      meta: { align: "right" },
      cell: ({ row: { original: p } }) => (
        <div className="flex items-center justify-end gap-1">
          <Button size="sm" variant="quiet" onClick={() => setEditing(p)}>
            <Pencil />
            {t("common.edit")}
          </Button>
          <ConfirmDialog
            trigger={
              <Button size="sm" variant="quietDanger" disabled={p.providers.length > 0}>
                <Trash2 />
                {t("common.delete")}
              </Button>
            }
            description={t("proxies.deleteConfirm", { name: p.name })}
            onConfirm={() => api.del(`/weir/v1/admin/proxies/${enc(p.id)}`)}
          />
        </div>
      ),
    }),
  ]);
  return (
    <>
      <PageHeader
        title={t("nav.pages.proxies")}
        description={t("proxies.description")}
        actions={
          <Button onClick={() => setEditing("new")}>
            <Plus />
            {t("proxies.add")}
          </Button>
        }
      />
      <ErrorAlert error={list.error} className="mb-4" />
      <Figures className="mb-6">
        <Figure label={t("proxies.count")} icon={Network} value={all.length} sub={t("proxies.inUse", { count: all.filter((p) => p.providers.length).length })} loading={list.isPending} />
        <Figure label={t("proxies.reachable")} icon={Activity} value={tested.length ? `${up.length} / ${tested.length}` : "—"} sub={down.length ? t("proxies.downCount", { count: down.length }) : t("proxies.ofTested")} tone={down.length ? "alert" : undefined} loading={list.isPending} />
        <Figure label={t("proxies.latency")} icon={Timer} value={latencies.length ? `${Math.round(latencies.reduce((a, b) => a + b, 0) / latencies.length)} ms` : "—"} sub={t("proxies.average")} loading={list.isPending} />
        <Figure label={t("proxies.providersBehind")} icon={Server} value={all.reduce((n, p) => n + p.providers.length, 0)} sub={t("proxies.providersSub")} loading={list.isPending} />
      </Figures>
      <Card className="py-0">
        <DataTable columns={cols} rowId={(p) => p.id} data={list.data} loading={list.isPending} search={t("common.search")} empty={t("proxies.empty")} sorting={[{ id: "name", desc: false }]} />
      </Card>
      <ProxyEditor proxy={editing} onClose={() => setEditing(null)} />
    </>
  );
}

// stateTones colors the states of a proxy.
const stateTones: Record<Proxy["state"], Tone> = { up: "ok", down: "bad", unknown: "off" };

// Health is a dot for the proxy's state: green, red, or gray before the
// first check.
function Health({ proxy }: { proxy: Proxy }) {
  const { t } = useTranslation();
  const tone = proxy.state === "unknown" ? "bg-muted-foreground/40" : proxy.state === "up" ? "bg-success" : "bg-destructive";
  return (
    <span className="relative grid size-2.5 shrink-0 place-items-center" role="img" aria-label={t(`proxies.states.${proxy.state}`)}>
      {proxy.state === "up" && <span className="absolute inset-0 animate-ping rounded-full bg-success/50 [animation-duration:2.4s]" />}
      <span className={`relative size-2.5 rounded-full ${tone}`} />
    </span>
  );
}

// ProxyState is what the background checks found, and since when a down
// proxy is down or when an up one was last checked.
export function ProxyState({ proxy }: { proxy: Proxy }) {
  const { t } = useTranslation();
  const at = proxy.state === "down" ? proxy.down_since : proxy.check?.at;
  return (
    <span className="flex flex-col items-start gap-1">
      <StatusPill tone={stateTones[proxy.state]} pulse={proxy.state === "down"}>
        {t(`proxies.states.${proxy.state}`)}
      </StatusPill>
      {at && (
        <Hint content={new Date(at).toLocaleString()}>
          <span className="text-xs whitespace-nowrap text-muted-foreground">{proxy.state === "down" ? t("proxies.downSince", { since: relative(at) }) : t("proxies.checkedAt", { when: relative(at) })}</span>
        </Hint>
      )}
    </span>
  );
}

// Outcome says what a test found in a line.
function Outcome({ check }: { check: ProxyCheck }) {
  const { t } = useTranslation();
  if (!check.ok) return <span className="line-clamp-2 max-w-72 text-destructive max-sm:max-w-none" title={check.error}>{check.error ?? t("common.failed")}</span>;
  return (
    <span className="flex flex-wrap items-center gap-x-2 tabular-nums">
      <span className="font-medium text-success">{check.latency_ms} ms</span>
      {check.ip && <code className="font-mono text-xs">{check.ip}</code>}
      {check.country && <Badge variant="outline">{check.country}</Badge>}
    </span>
  );
}

// TestCell shows the last test and runs a new one.
function TestCell({ proxy }: { proxy: Proxy }) {
  const { t } = useTranslation();
  const test = useMutation({
    meta: { inline: true, invalidates: [["proxies"]] },
    mutationFn: () => api.post<ProxyCheck>(`/weir/v1/admin/proxies/${enc(proxy.id)}/test`),
  });
  const check = test.data ?? proxy.check;
  return (
    <div className="flex items-center gap-3">
      <Button size="xs" variant="outline" disabled={test.isPending} onClick={() => test.mutate()}>
        {test.isPending ? <Spinner /> : <Activity />}
        {t("proxies.test")}
      </Button>
      <div className="flex min-w-0 flex-col text-sm">
        {test.error ? <span className="text-destructive">{test.error.message}</span> : check ? <Outcome check={check} /> : <span className="text-muted-foreground">{t("proxies.untested")}</span>}
        {check && !test.isPending && (
          <Hint content={new Date(check.at).toLocaleString()}>
            <span className="text-xs text-muted-foreground">{relative(check.at)}</span>
          </Hint>
        )}
      </div>
    </div>
  );
}

const schema = z.object({
  name: required,
  url: z
    .string()
    .trim()
    .refine((v) => {
      try {
        const u = new URL(v);
        return schemes.includes(u.protocol) && !!u.hostname && !u.username && (u.pathname === "" || u.pathname === "/");
      } catch {
        return false;
      }
    }, { error: () => "" }),
  username: z.string().trim(),
  password: z.string(),
  description: z.string().trim(),
});

type Values = z.input<typeof schema>;

const valuesOf = (p?: Proxy): Values => ({ name: p?.name ?? "", url: p?.url ?? "", username: p?.username ?? "", password: "", description: p?.description ?? "" });

// ProxyEditor adds a proxy or edits one, and tests what is typed before
// it is saved. An edit keeps the password unless a new one is typed.
function ProxyEditor({ proxy, onClose }: { proxy: Proxy | "new" | null; onClose: () => void }) {
  const { t } = useTranslation();
  const isNew = proxy === "new";
  const editing = proxy && proxy !== "new" ? proxy : undefined;
  const form = useForm({ resolver: zodResolver(schema), values: valuesOf(editing), resetOptions: { keepDirtyValues: false } });
  const [url, username, password] = useWatch({ control: form.control, name: ["url", "username", "password"] });
  const test = useMutation({
    meta: { inline: true, invalidates: false },
    mutationFn: (v: Values) =>
      editing && !v.password && v.url === editing.url && v.username === (editing.username ?? "")
        ? api.post<ProxyCheck>(`/weir/v1/admin/proxies/${enc(editing.id)}/test`)
        : api.post<ProxyCheck>("/weir/v1/admin/proxies/test", { url: v.url.trim(), username: v.username.trim(), password: v.password }),
  });
  return (
    <FormDialog
      form={form}
      open={proxy !== null}
      onOpenChange={(next) => {
        if (!next) {
          test.reset();
          onClose();
        }
      }}
      title={isNew ? t("proxies.add") : t("proxies.edit")}
      description={editing && editing.providers.length > 0 ? t("proxies.editShared", { count: editing.providers.length }) : undefined}
      onSubmit={(v) => {
        const body: Record<string, unknown> = { name: v.name, url: v.url, username: v.username, description: v.description };
        if (v.password || isNew) body.password = v.password;
        if (!v.username) body.password = "";
        return editing ? api.patch(`/weir/v1/admin/proxies/${enc(editing.id)}`, body) : api.post("/weir/v1/admin/proxies", body);
      }}
    >
      <FormField control={form.control} name="name" label={t("common.name")}>
        {(field) => <Input {...field} placeholder="tokyo-1" autoComplete="off" />}
      </FormField>
      <FormField control={form.control} name="url" label={t("proxies.address")} description={t("proxies.addressHint")}>
        {(field) => <Input {...field} placeholder="socks5://10.0.0.8:1080" spellCheck={false} autoComplete="off" className="font-mono text-[13px]" />}
      </FormField>
      <div className="grid gap-4 sm:grid-cols-2">
        <FormField control={form.control} name="username" label={t("proxies.username")}>
          {(field) => <Input {...field} autoComplete="off" spellCheck={false} />}
        </FormField>
        <FormField control={form.control} name="password" label={t("login.password")} description={editing?.has_password ? t("proxies.keepPassword") : undefined}>
          {(field) => <Input {...field} type="password" autoComplete="new-password" disabled={!username} />}
        </FormField>
      </div>
      <FormField control={form.control} name="description" label={t("proxies.note")}>
        {(field) => <Textarea {...field} rows={2} placeholder={t("proxies.notePlaceholder")} />}
      </FormField>
      <div className="flex flex-wrap items-center gap-3 rounded-xl border bg-muted/40 p-3">
        <Button type="button" size="sm" variant="outline" disabled={test.isPending || !schema.shape.url.safeParse(url).success} onClick={() => test.mutate({ ...form.getValues(), password })}>
          {test.isPending ? <Spinner data-icon="inline-start" /> : <Activity data-icon="inline-start" />}
          {t("proxies.testNow")}
        </Button>
        <span className="min-w-0 text-sm">{test.error ? <span className="text-destructive">{test.error.message}</span> : test.data ? <Outcome check={test.data} /> : <span className="text-muted-foreground">{t("proxies.testHint")}</span>}</span>
      </div>
    </FormDialog>
  );
}
