import { useQuery } from "@tanstack/react-query";
import { useCallback, useMemo } from "react";
import { cn } from "cn";

import { useSession } from "@/context/session";
import { providersQuery } from "@/lib/queries";
import { brandOfModel, brandOfPreset, dimInDark, monochrome } from "@/lib/brands";

// The vendors' marks, from LobeHub's icon set (scripts/brands.sh). Vite
// emits each as a file, or a data: URL when small; the CSP's img-src
// allows both. An <img> keeps their gradients' ids apart.
const marks = import.meta.glob<string>("../assets/brands/*.svg", { eager: true, query: "?url", import: "default" });
const url = (brand: string) => marks[`../assets/brands/${brand}.svg`];

const sizes = { xs: "size-3.5", sm: "size-4", md: "size-5", lg: "size-7", xl: "size-16" } as const;
const tiles = { xs: "size-5 rounded-md", sm: "size-6 rounded-md", md: "size-8 rounded-lg", lg: "size-11 rounded-xl", xl: "size-24 rounded-2xl" } as const;

export type BrandSize = keyof typeof sizes;

// BrandMark draws a vendor's mark, or, for a brand it has no mark for,
// the name's first letter. One-color marks are drawn in ink, light in
// the dark scheme (inverted, and turned back to their hue where they
// have a colored part). tile sets it on a rounded tile.
export function BrandMark({ brand, name, size = "sm", tile, className }: { brand?: string; name?: string; size?: BrandSize; tile?: boolean; className?: string }) {
  const src = brand ? url(brand) : undefined;
  const mark = src ? (
    <img src={src} alt="" aria-hidden="true" draggable={false} className={cn("shrink-0 select-none", sizes[size], monochrome.has(brand!) && "dark:invert dark:hue-rotate-180", !tile && dimInDark.has(brand!) && "dark:rounded-[30%] dark:bg-white/85 dark:p-px", !tile && className)} />
  ) : (
    <span aria-hidden="true" className={cn("grid shrink-0 place-items-center rounded-[30%] bg-muted font-semibold text-muted-foreground uppercase", sizes[size], size === "xl" ? "text-3xl" : size === "lg" ? "text-sm" : "text-[0.6rem]", !tile && className)}>
      {(name ?? "?").replace(/^[^a-z0-9]+/i, "").charAt(0) || "?"}
    </span>
  );
  if (!tile) return mark;
  return <span className={cn("grid shrink-0 place-items-center bg-card shadow-soft ring-1 ring-border", src && dimInDark.has(brand!) && "dark:bg-white/90", "transition-transform duration-300 ease-out", tiles[size], className)}>{mark}</span>;
}

// PresetMark is the mark of a provider preset.
export function PresetMark({ preset, ...rest }: { preset?: string; size?: BrandSize; tile?: boolean; className?: string }) {
  return <BrandMark brand={brandOfPreset(preset)} name={preset || "custom"} {...rest} />;
}

// ModelMark is the mark of the vendor whose model it is, read from its
// name; failing that, the mark of the provider that served it.
export function ModelMark({ model, provider, ...rest }: { model?: string; provider?: string; size?: BrandSize; tile?: boolean; className?: string }) {
  const ofProvider = useProviderBrand();
  return <BrandMark brand={brandOfModel(model) ?? ofProvider(provider)} name={model} {...rest} />;
}

// ProviderMark is the mark of a configured provider, by its preset.
export function ProviderMark({ provider, ...rest }: { provider?: string; size?: BrandSize; tile?: boolean; className?: string }) {
  const ofProvider = useProviderBrand();
  return <BrandMark brand={ofProvider(provider)} name={provider} {...rest} />;
}

// useProviderBrand looks up the brand of a provider by its name, from the
// cached list of providers, which only admins may read.
export function useProviderBrand(): (provider?: string) => string | undefined {
  const { admin } = useSession();
  const list = useQuery({ ...providersQuery, enabled: admin });
  const byName = useMemo(() => new Map((list.data ?? []).map((p) => [p.name, p.preset])), [list.data]);
  return useCallback((provider?: string) => (provider ? brandOfPreset(byName.get(provider)) : undefined), [byName]);
}

// Labelled sets a mark before a label, the two kept on one line.
export function Labelled({ mark, children, className }: { mark: React.ReactNode; children: React.ReactNode; className?: string }) {
  return (
    <span className={cn("inline-flex min-w-0 items-center gap-2", className)}>
      {mark}
      <span className="min-w-0 truncate">{children}</span>
    </span>
  );
}
