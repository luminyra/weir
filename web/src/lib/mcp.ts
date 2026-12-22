import type { MCPServer } from "@/lib/api";

// serverName is what weir takes as a server's name: the prefix of its
// tools' names.
export const serverName = /^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/;

// How an edit treats the token and the headers a server has, which weir
// never shows: it keeps them, or puts what the form holds in their place.
export type Credentials = "keep" | "replace";

export interface ServerForm {
  name: string;
  description: string;
  url: string;
  credentials: Credentials;
  token: string;
  headers: Record<string, unknown>;
  timeout: number | undefined;
  max_result: number | undefined;
  rpm: number | undefined;
  log_arguments: boolean;
}

// serverBody is the request that creates a server, or changes one.
export function serverBody(v: ServerForm, server?: MCPServer): Record<string, unknown> {
  const body: Record<string, unknown> = {
    name: v.name,
    description: v.description,
    url: v.url,
    timeout_ms: (v.timeout ?? 0) * 1000,
    max_result_bytes: (v.max_result ?? 0) * 1024,
    rpm: v.rpm ?? 0,
    log_arguments: v.log_arguments,
  };
  if (!server || v.credentials === "replace") {
    body.token = v.token;
    body.headers = v.headers;
  }
  return body;
}

// moved reports whether a URL leads to another host than the server's, to
// which weir does not send the credentials it has.
export function moved(server: MCPServer | undefined, url: string): boolean {
  if (!server || (!server.has_token && !server.header_names?.length)) return false;
  try {
    return new URL(url).origin !== new URL(server.url).origin;
  } catch {
    return false;
  }
}
