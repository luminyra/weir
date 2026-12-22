// The console's theme colors: weir's blue, presets of styles.css, and a
// custom color.
export const accents = ["blue", "butter", "violet", "teal", "emerald", "orange", "pink", "graphite", "custom"] as const;
export type Accent = (typeof accents)[number];

export const defaultAccent: Accent = "blue";

function known(name: string | null): name is Accent {
  return (accents as readonly string[]).includes(name ?? "");
}

// readAccent is the theme color a browser keeps, or the default. picked is
// what was picked since blue became the default; earlier is what consoles
// before that kept, which wrote down their default, butter, without anyone
// picking it, and whose ocean is now blue.
export function readAccent(picked: string | null, earlier: string | null): Accent {
  if (known(picked)) return picked;
  return known(earlier) && earlier !== "butter" ? earlier : defaultAccent;
}
