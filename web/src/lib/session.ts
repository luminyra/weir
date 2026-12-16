import { createContext, useContext } from "react";

import type { ConsoleConfig, Me } from "./api";

export interface Session {
  config: ConsoleConfig;
  me: Me;
  admin: boolean;
  signOut: () => void;
}

export const SessionContext = createContext<Session | null>(null);

export function useSession(): Session {
  const s = useContext(SessionContext);
  if (!s) throw new Error("no session");
  return s;
}

const storageKey = "weir.token";

// Tokens stay in sessionStorage unless the user asks to be remembered.
export function savedToken(): string {
  return sessionStorage.getItem(storageKey) ?? localStorage.getItem(storageKey) ?? "";
}

export function saveToken(token: string, remember: boolean) {
  (remember ? localStorage : sessionStorage).setItem(storageKey, token);
}

export function forgetToken() {
  sessionStorage.removeItem(storageKey);
  localStorage.removeItem(storageKey);
}
