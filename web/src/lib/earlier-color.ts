// keepEarlierColor carries over the theme color picked in consoles from
// before blue became the default. They wrote down their own default,
// butter, without anyone picking it.
export function keepEarlierColor() {
  try {
    const earlier = localStorage.getItem("weir.accent");
    if (earlier && earlier !== "butter" && !localStorage.getItem("weir.theme-color")) localStorage.setItem("weir.theme-color", earlier);
  } catch {
    // A browser that keeps nothing has nothing to carry over.
  }
}
