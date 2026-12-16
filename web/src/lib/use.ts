import { useCallback, useEffect, useRef, useState } from "react";

import { api } from "./api";

export interface Loaded<T> {
  data?: T;
  error?: Error;
  loading: boolean;
  reload: () => void;
}

// useLoad runs load whenever deps change and keeps the last result while
// a reload is in flight, so tables do not flash empty.
export function useLoad<T>(load: () => Promise<T>, deps: unknown[]): Loaded<T> {
  const [state, setState] = useState<{ data?: T; error?: Error; loading: boolean }>({ loading: true });
  const [tick, setTick] = useState(0);
  const latest = useRef(load);
  latest.current = load;
  useEffect(() => {
    let live = true;
    setState((s) => ({ ...s, loading: true }));
    latest.current().then(
      (data) => live && setState({ data, loading: false }),
      (error: Error) => live && setState((s) => ({ data: s.data, error, loading: false })),
    );
    return () => {
      live = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick]);
  const reload = useCallback(() => setTick((t) => t + 1), []);
  return { ...state, reload };
}

type Paged = Record<string, unknown> & { next?: string };

// listAll reads every page of a list that stays small, such as members
// or providers.
export async function listAll<T>(path: string, name: string, query: Record<string, string> = {}): Promise<T[]> {
  const out: T[] = [];
  let after = "";
  for (let i = 0; i < 50; i++) {
    const page = await api.get<Paged>(path, { ...query, limit: 200, after });
    out.push(...((page[name] as T[] | undefined) ?? []));
    if (!page.next) break;
    after = page.next;
  }
  return out;
}

// usePaged reads a long list, such as the usage log, a page at a time.
export function usePaged<T>(path: string, name: string, query: Record<string, string>, limit = 50) {
  const [items, setItems] = useState<T[]>([]);
  const [next, setNext] = useState<string | undefined>();
  const [error, setError] = useState<Error | undefined>();
  const [loading, setLoading] = useState(false);
  const key = JSON.stringify([path, query]);
  const fetchPage = useCallback(
    async (after: string, append: boolean) => {
          setLoading(true);
      try {
        const page = await api.get<Paged>(path, { ...query, limit, after });
        const got = (page[name] as T[] | undefined) ?? [];
        setItems((prev) => (append ? [...prev, ...got] : got));
        setNext(page.next);
        setError(undefined);
      } catch (e) {
        setError(e as Error);
      } finally {
        setLoading(false);
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [key, limit],
  );
  useEffect(() => {
    fetchPage("", false);
  }, [fetchPage]);
  return { items, error, loading, more: next ? () => fetchPage(next, true) : undefined, reload: () => fetchPage("", false) };
}
