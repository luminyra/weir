import { useEffect, useState } from "react";

// Routes live in the hash, so weir serves one file for every page and a
// reload never reaches the API's paths.
export function useRoute(): string {
  const [route, setRoute] = useState(current);
  useEffect(() => {
    const on = () => setRoute(current());
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  return route;
}

function current(): string {
  return window.location.hash.replace(/^#\/?/, "").split("?")[0] || "";
}

export function go(route: string) {
  window.location.hash = "/" + route;
}
