import { EntityIcon } from "@luminyra/console/entity-icon";

import { ModelMark } from "@/components/brand";
import { brandOfModel } from "@/lib/brands";

// RouteMark is a route's icon: the mark of the vendor its name speaks of, or,
// for a name of the owner's own, that of any route.
export function RouteMark({ name }: { name: string }) {
  return <EntityIcon kind="route" mark={brandOfModel(name) ? <ModelMark model={name} size="sm" /> : undefined} />;
}
