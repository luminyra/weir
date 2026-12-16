import { useState } from "react";

export * from "./controls";
export * from "./display";
export * from "./overlays";

// JSON editing for the members of a resource that the forms do not cover.
export function useJSON(initial: unknown) {
  const [text, setText] = useState(() => JSON.stringify(initial, null, 2));
  const parse = (): unknown => {
    try {
      return JSON.parse(text);
    } catch (e) {
      throw new Error("JSON: " + (e as Error).message);
    }
  };
  return { text, setText, parse, reset: (v: unknown) => setText(JSON.stringify(v, null, 2)) };
}
