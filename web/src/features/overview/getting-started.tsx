import { Button } from "@luminyra/console/ui/button";
import { useQuery } from "@tanstack/react-query";
import { Link, linkOptions } from "@tanstack/react-router";
import { cn } from "cn";
import { ArrowRight, Check, X } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { keysQuery, membersQuery, providersQuery, routesQuery } from "@/lib/queries";

const dismissedKey = "weir.started";

// GettingStarted walks a new gateway through the four things it needs
// before a client can call it: a provider, a route, a member and a key.
// It shows until all four are done or it is dismissed, and links each
// step to the page where it is done.
export function GettingStarted({ requests }: { requests: number }) {
  const { t } = useTranslation();
  const [dismissed, setDismissed] = useState(() => localStorage.getItem(dismissedKey) === "1");
  const providers = useQuery(providersQuery);
  const routes = useQuery(routesQuery);
  const members = useQuery(membersQuery);
  const keys = useQuery(keysQuery());
  if (dismissed || [providers, routes, members, keys].some((q) => q.isPending)) return null;
  // Each step links to the page where it is done, opening its form when
  // the page has one.
  const steps = [
    { done: (providers.data?.length ?? 0) > 0, title: t("start.provider"), note: t("start.providerNote"), link: linkOptions({ to: "/providers", search: { create: 1 } }) },
    { done: (routes.data?.length ?? 0) > 0, title: t("start.route"), note: t("start.routeNote"), link: linkOptions({ to: "/routes" }) },
    { done: (members.data ?? []).some((m) => m.role !== "admin"), title: t("start.member"), note: t("start.memberNote"), link: linkOptions({ to: "/members" }) },
    { done: (keys.data ?? []).some((k) => !k.admin && !k.revoked_at), title: t("start.key"), note: t("start.keyNote"), link: linkOptions({ to: "/keys", search: { create: 1 } }) },
  ];
  const done = steps.filter((s) => s.done).length;
  if (done === steps.length && requests > 0) return null;
  const next = steps.findIndex((s) => !s.done);
  return (
    <section aria-label={t("start.title")} className="mb-6 rounded-2xl border bg-card p-6">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h2 className="text-section">{t("start.title")}</h2>
          <p className="mt-0.5 text-sm text-muted-foreground">{t("start.note", { done, total: steps.length })}</p>
        </div>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={t("start.dismiss")}
          onClick={() => {
            localStorage.setItem(dismissedKey, "1");
            setDismissed(true);
          }}
        >
          <X />
        </Button>
      </div>
      <div className="mt-4 h-1.5 overflow-hidden rounded-full bg-muted" aria-hidden="true">
        <div className="h-full w-(--done) rounded-full bg-primary transition-[width]" style={{ "--done": `${(done / steps.length) * 100}%` } as React.CSSProperties} />
      </div>
      <ol className="mt-5 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {steps.map((s, i) => (
          <li key={s.link.to}>
            <Link {...s.link} className={cn("group flex h-full gap-3 rounded-xl border p-4 outline-ring transition-colors hover:bg-muted/50 focus-visible:outline-2", i === next && "border-primary bg-brand-wash/60 hover:bg-brand-wash")}>
              <span className={cn("grid size-7 shrink-0 place-items-center rounded-full text-xs font-semibold", s.done ? "bg-success text-white" : i === next ? "bg-primary text-primary-foreground" : "bg-muted text-muted-foreground")}>{s.done ? <Check className="size-4" /> : i + 1}</span>
              <span className="flex min-w-0 flex-col gap-0.5">
                <span className={cn("flex items-center gap-1 text-sm font-medium", s.done && "text-muted-foreground line-through")}>
                  {s.title}
                  {!s.done && <ArrowRight className="size-3.5 opacity-0 transition-opacity group-hover:opacity-100" aria-hidden="true" />}
                </span>
                <span className="text-xs text-muted-foreground">{s.note}</span>
              </span>
            </Link>
          </li>
        ))}
      </ol>
    </section>
  );
}
