import { createWard, SessionOver } from "@luminyra/console/lib/ward";

export { callback, SessionOver, type WardProvider } from "@luminyra/console/lib/ward";

// ward is how the console signs in at ward and keeps the session, for the
// tab's life.
export const ward = createWard({ pending: "weir.oidc", session: "weir.ward" });

export interface Organization {
  id: string;
  name: string;
}

// organizations lists the ward organizations of the signed-in user.
export async function organizations(): Promise<Organization[]> {
  const access = await ward.bearer();
  const t = ward.provider();
  if (!t) throw new SessionOver("not signed in at ward");
  // ward holds a browser to the allowed origins of the app it names.
  const res = await fetch(`${t.issuer.replace(/\/+$/, "")}/v1/me/organizations`, { credentials: "omit", headers: { Authorization: `Bearer ${access}`, "X-Ward-App": t.client_id } });
  if (!res.ok) throw new Error(`ward's organizations: ${res.status} ${res.statusText}`);
  const body: { organizations?: { organization?: { organizationId?: string; name?: string } }[] } = await res.json();
  return (body.organizations ?? []).flatMap(({ organization: o }) => (o?.organizationId ? [{ id: o.organizationId, name: o.name || o.organizationId }] : []));
}
