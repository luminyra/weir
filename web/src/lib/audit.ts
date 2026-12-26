// The words of weir's audit log, for its filters. An entry may have others, as
// from a newer weir.
export const actions = ["create", "update", "put", "delete", "disable", "readmit", "grant", "revoke", "update_profile", "password", "sync"];
export const resources = ["provider", "credential", "proxy", "route", "model", "catalog", "application", "project", "member", "key", "budget", "safety_policy", "mcp_server", "alert"];

// Changes is what an entry's detail says: the fields that were set without
// their values, as those of a provider, and the others with theirs.
export interface Changes {
  set: string[];
  values: [string, unknown][];
}

// What says which thing an entry is of comes first, then what it was before.
const order = (field: string) => (["name", "label", "provider"].includes(field) ? 0 : field.startsWith("previous_") ? 1 : 2);

// changes reads an entry's detail. It leaves out what is empty, weir's own
// revision, and what a thing was made or deleted without: false and zero.
export function changes(action: string, detail: Record<string, unknown> | undefined): Changes {
  const out: Changes = { set: [], values: [] };
  const whole = action === "create" || action === "delete";
  for (const [k, v] of Object.entries(detail ?? {})) {
    const [, set] = /^set_(.+)$/.exec(k) ?? /^(credential|secret)_changed$/.exec(k) ?? [];
    if (set) {
      if (v) out.set.push(set);
    } else if (k !== "revision" && v !== null && v !== "" && !(whole && !v)) out.values.push([k, v]);
  }
  out.values.sort(([a], [b]) => order(a) - order(b));
  return out;
}
