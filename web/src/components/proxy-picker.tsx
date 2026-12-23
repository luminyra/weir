import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Input } from "@luminyra/console/ui/input";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { proxiesQuery } from "@/lib/queries";

// ProxyChoice is how a provider reaches its upstream: through the
// server's environment proxy, a proxy of the pool by ID, or a URL of its
// own.
export interface ProxyChoice {
  id: string;
  url: string;
}

const env = "@env";
const own = "@own";

// proxyBody is the PATCH members for a choice: exactly one of proxy and
// proxy_id is set, the other cleared.
export function proxyBody(c: ProxyChoice): { proxy: string; proxy_id: string | null } {
  return c.id ? { proxy: "", proxy_id: c.id } : { proxy: c.url.trim(), proxy_id: null };
}

// ProxyPicker picks a provider's proxy: the pool's proxies first, each
// with how its last test went, then a URL of its own.
export function ProxyPicker({ id, value, onChange, invalid }: { id?: string; value: ProxyChoice; onChange: (c: ProxyChoice) => void; invalid?: boolean }) {
  const { t } = useTranslation();
  const proxies = useQuery(proxiesQuery);
  const [mode, setMode] = [value.id || (value.url ? own : env), (m: string) => onChange(m === env ? { id: "", url: "" } : m === own ? { id: "", url: value.url } : { id: m, url: "" })];
  const items = [
    { value: env, label: t("proxies.environment") },
    ...(proxies.data ?? []).map((p) => ({ value: p.id, label: p.name, detail: p.check ? (p.check.ok ? `${p.check.latency_ms} ms${p.check.country ? ` · ${p.check.country}` : ""}` : t("proxies.down")) : new URL(p.url).host })),
    { value: own, label: t("proxies.custom") },
  ];
  return (
    <div className="flex flex-col gap-2">
      <SelectDropdown id={id} items={items} value={mode} onChange={setMode} />
      {mode === own && <Input value={value.url} aria-invalid={invalid} placeholder="http://127.0.0.1:7890" spellCheck={false} autoComplete="off" className="font-mono text-[13px]" onChange={(e) => onChange({ id: "", url: e.target.value })} />}
      {(proxies.data?.length ?? 0) === 0 && !proxies.isPending && (
        <p className="text-xs text-muted-foreground">
          {t("proxies.noneYet")}{" "}
          <Link to="/proxies" className="text-link underline-offset-4 hover:underline">
            {t("proxies.manage")}
          </Link>
        </p>
      )}
    </div>
  );
}
