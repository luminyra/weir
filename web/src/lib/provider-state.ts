import type { Provider } from "./api";

export type ProviderState = "ok" | "partial" | "off";

// stateOf is how a provider stands: off, on with some credentials off, or on.
export function stateOf(p: Pick<Provider, "disabled" | "credentials">): ProviderState {
  const creds = p.credentials ?? [];
  return p.disabled || (creds.length > 0 && creds.every((c) => c.disabled)) ? "off" : creds.some((c) => c.disabled) ? "partial" : "ok";
}
