import { createContext, useContext } from "react";

import type { ConsoleConfig, Me } from "@/lib/api";
import { forgetWard, type WardProvider } from "@/lib/ward";

// Session is who signed in to which weir; admin keys see the whole
// console, any other key its own account.
export interface Session {
  config: ConsoleConfig;
  me: Me;
  admin: boolean;
  // ward is the ward that signs members in, and says who they are and
  // their roles; null when weir keeps its own members.
  ward: WardProvider | null;
  // atWard says whether this session was signed in at ward.
  atWard: boolean;
  signOut: () => void;
  // update replaces who signed in after they changed their own profile.
  update: (me: Me) => void;
}

export const SessionContext = createContext<Session | null>(null);

export function useSession(): Session {
  const session = useContext(SessionContext);
  if (!session) throw new Error("useSession must be used within a signed-in console");
  return session;
}

const storageKey = "weir.token";

// The token is a key, or stands for a password or ward session (see
// lib/api.ts). Tokens stay in sessionStorage unless the user asks to be remembered.
export function savedToken(): string {
  return sessionStorage.getItem(storageKey) ?? localStorage.getItem(storageKey) ?? "";
}

export function saveToken(token: string, remember: boolean) {
  (remember ? localStorage : sessionStorage).setItem(storageKey, token);
}

export function forgetToken() {
  sessionStorage.removeItem(storageKey);
  localStorage.removeItem(storageKey);
  forgetWard();
}
