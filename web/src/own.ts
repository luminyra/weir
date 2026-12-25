import type { Product } from "@luminyra/console/console";
import { type ConsoleMutationMeta, createQueryClient } from "@luminyra/console/lib/query";

import { BulkError } from "@/lib/bulk";
import { productArt } from "@/product-art";

declare module "@tanstack/react-query" {
  interface Register {
    mutationMeta: ConsoleMutationMeta;
  }
}

// What this console has of its own, whether it stands alone (main.tsx) or in
// another page (embed.tsx).

export const product: Product = { name: "weir", ...productArt };

// A bulk change that failed for some items was done for others.
export const queryClient = (onExpired: () => void) => createQueryClient({ onExpired, changedAnyway: (error) => error instanceof BulkError && error.partial });
