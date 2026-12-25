import { useAppProfiles } from "@luminyra/console/lib/apps";
import { tintAt, tintOf } from "@luminyra/console/lib/avatar";
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";

import { useSession } from "@/context/session";
import type { Application } from "@/lib/api";
import { appsQuery } from "@/lib/queries";

const trimmed = (issuer = "") => issuer.replace(/\/+$/, "");

// useAppMark is how an application is drawn everywhere in the console, for
// AppMark: the icon of the app at ward that it is linked to, and the tint of
// its letters. Applications take the tints in the order they were created, so
// that the first eight all differ and a new one changes none of the others.
// Their names are weir's own. at tells what an application's app is at ward.
// While it is not enabled it reads nothing.
export function useAppMark(enabled = true) {
  const { ward } = useSession();
  const { data } = useQuery({ ...appsQuery, enabled });
  const { linked, tints } = useMemo(() => {
    const order = [...(data ?? [])].sort((a, b) => a.created_at.localeCompare(b.created_at) || a.id.localeCompare(b.id));
    // Only the ward that signs in here is one the console may ask.
    const here = (a: Application) => !!a.ward_app_id && !!ward && (!a.ward_issuer || trimmed(a.ward_issuer) === trimmed(ward.issuer));
    return { linked: new Map(order.filter(here).map((a) => [a.id, a.ward_app_id!])), tints: new Map(order.map((a, place) => [a.id, tintAt(place)])) };
  }, [data, ward]);
  const ids = useMemo(() => [...linked.values()], [linked]);
  const profiles = useAppProfiles(ward?.issuer, ids);
  return useMemo(() => {
    const at = (id: string) => profiles.get(linked.get(id) ?? "");
    return { at, mark: ({ id, name }: Pick<Application, "id" | "name">) => ({ id, name, icon: at(id)?.icon_url, tint: tints.get(id) ?? tintOf(id) }) };
  }, [profiles, linked, tints]);
}
