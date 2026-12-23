import { EntityIcon } from "@luminyra/console/entity-icon";

import { ProviderMark, useProviderBrand } from "@/components/brand";

// ProviderIcon is a provider in a flow graph: its vendor's mark, or the icon
// of any provider where weir has no mark, with its color.
export function ProviderIcon({ provider, color }: { provider: string; color: string }) {
  const brand = useProviderBrand()(provider);
  return <EntityIcon kind="provider" mark={brand && <ProviderMark provider={provider} size="sm" />} color={color} />;
}
