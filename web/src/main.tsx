import "@/zod";
import { renderConsole } from "@luminyra/console/console";
import { type ConsoleMutationMeta, createQueryClient } from "@luminyra/console/lib/query";
import { startTheme } from "@luminyra/console/theme-provider";

import { productArt } from "./product-art";
import { App, expireSession } from "@/app";
import { ready } from "@/i18n";
import { keepEarlierColor } from "@/lib/earlier-color";
import { BulkError } from "@/lib/bulk";
import "sonner/dist/styles.css";
import "@/styles.css";

declare module "@tanstack/react-query" {
  interface Register {
    mutationMeta: ConsoleMutationMeta;
  }
}

keepEarlierColor();
startTheme("weir");
// The active language is loaded before the first render, so no raw
// keys show while another language's chunk arrives.
await ready;
renderConsole(<App />, {
  product: { name: "weir", ...productArt },
  // A bulk change that failed for some items was done for others.
  queryClient: createQueryClient({ onExpired: expireSession, changedAnyway: (error) => error instanceof BulkError && error.partial }),
});
