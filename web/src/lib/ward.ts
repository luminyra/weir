import type { Connection } from "@luminyra/console/embed";
import { createWard, SessionOver, type WardProvider } from "@luminyra/console/lib/ward";

export { callback, SessionOver, type WardProvider } from "@luminyra/console/lib/ward";

// ward is how the console signs in at ward and keeps the session, for the
// tab's life.
export const ward = createWard({ pending: "weir.oidc", session: "weir.ward" });

// Host is the page that this console is embedded in. actFor makes the session
// it keeps speak for an organization; one that cannot leaves it where it is.
export type Host = Connection & { actFor?: (organization: string) => Promise<void> };

// Acting is the session at ward that weir and ward are called with: the
// console's own or, embedded, its host's.
interface Acting {
  bearer: () => Promise<string>;
  provider: () => WardProvider | null;
  actFor?: (organization: string) => Promise<void>;
}
let acting: Acting = ward;

// actThrough takes the session of the page this console is embedded in.
export function actThrough({ bearer, ward, actFor }: Host) {
  acting = { bearer, provider: () => ward, actFor };
}

export const bearer = () => acting.bearer();

// switches says whether the session can be made to speak for another
// organization.
export const switches = () => acting.actFor !== undefined;

// actFor makes the session speak for an organization, or for none.
export async function actFor(organization: string): Promise<void> {
  if (!acting.actFor) throw new Error("this session cannot change its organization");
  await acting.actFor(organization);
}

export interface Organization {
  id: string;
  name: string;
}

// organizations lists the ward organizations of the signed-in user.
export async function organizations(): Promise<Organization[]> {
  const access = await acting.bearer();
  const t = acting.provider();
  if (!t) throw new SessionOver("not signed in at ward");
  // ward holds a browser to the allowed origins of the app it names.
  const res = await fetch(`${t.issuer.replace(/\/+$/, "")}/v1/me/organizations`, { credentials: "omit", headers: { Authorization: `Bearer ${access}`, "X-Ward-App": t.client_id } });
  if (!res.ok) throw new Error(`ward's organizations: ${res.status} ${res.statusText}`);
  const body: { organizations?: { organization?: { organizationId?: string; name?: string } }[] } = await res.json();
  return (body.organizations ?? []).flatMap(({ organization: o }) => (o?.organizationId ? [{ id: o.organizationId, name: o.name || o.organizationId }] : []));
}
