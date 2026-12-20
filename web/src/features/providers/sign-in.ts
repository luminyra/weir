// The presets whose credential is an account signed in through the
// browser rather than a key: they are linked, not pasted, and are not
// tested from the console.
export const signInPresets = ["codex", "chatgpt-plan", "claude-oauth", "grok-oauth"] as const;

// signsIn is whether a provider of the preset links an account by signing in.
export const signsIn = (preset?: string) => (signInPresets as readonly string[]).includes(preset ?? "");
