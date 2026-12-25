import { useAppProfiles } from "@luminyra/console/lib/apps";
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";

import { useSession } from "@/context/session";
import type { Application } from "@/lib/api";
import { appsQuery } from "@/lib/queries";

const trimmed = (issuer = "") => issuer.replace(/\/+$/, "");

// useAppMark is how an application is drawn everywhere in the console, for
// AppMark: as the app at ward that it is linked to, with that one's icon and
// tint, or as itself while it is linked to none. Its name is weir's own. at
// tells what an application's app is at ward.
// While it is not enabled it reads nothing.
export function useAppMark(enabled = true) {
  const { ward } = useSession();
  const { data } = useQuery({ ...appsQuery, enabled });
  const linked = useMemo(() => {
    // Only the ward that signs in here is one the console may ask.
    const here = (a: Application) => !!a.ward_app_id && !!ward && (!a.ward_issuer || trimmed(a.ward_issuer) === trimmed(ward.issuer));
    return new Map((data ?? []).filter(here).map((a) => [a.id, a.ward_app_id!]));
  }, [data, ward]);
  const ids = useMemo(() => [...linked.values()], [linked]);
  const profiles = useAppProfiles(ward?.issuer, ids);
  return useMemo(() => {
    const at = (id: string) => profiles.get(linked.get(id) ?? "");
    return { at, mark: ({ id, name }: Pick<Application, "id" | "name">) => ({ id: linked.get(id) ?? id, name, icon: at(id)?.icon_url }) };
  }, [profiles, linked]);
}
