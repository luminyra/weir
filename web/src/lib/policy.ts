import type { SafetyPolicy } from "@/lib/api";

// detectors and actions are what weir's content policies know.
export const detectors = ["email", "phone", "china_id", "bank_card", "api_key"] as const;
export const actions = ["log", "mask", "block"] as const;

type Rules = Pick<SafetyPolicy, "word_lists" | "detectors">;

// lines are the words typed one per line, trimmed, without repeats.
export function lines(text: string): string[] {
  return [...new Set(text.split("\n").map((l) => l.trim()).filter(Boolean))];
}

// strictest is the strongest action a policy's word lists and detectors
// take, or undefined when it has none.
export function strictest(p: Rules): (typeof actions)[number] | undefined {
  const used = new Set([...(p.word_lists ?? []).map((l) => l.action), ...Object.values(p.detectors ?? {})]);
  return actions.findLast((a) => used.has(a));
}
