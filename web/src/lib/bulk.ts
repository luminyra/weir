import i18next from "i18next";
import { toast } from "sonner";

// BulkError is a change that failed for some of its items; partial says
// some others were done, so the lists they are in have changed.
export class BulkError extends Error {
  constructor(
    message: string,
    readonly partial: boolean,
  ) {
    super(message);
  }
}

// runAll applies one change to many items, two at a time. When every item
// is done it says so in a toast; when any failed it throws an error that
// says how many failed and the first reason, for the caller to show: a
// dialog shows it in place and stays open, any other mutation in a toast
// (see main.tsx), so it is never shown twice.
export async function runAll<T>(items: T[], each: (item: T) => Promise<unknown>): Promise<void> {
  let ok = 0;
  const errors: string[] = [];
  for (let i = 0; i < items.length; i += 2) {
    const done = await Promise.allSettled(items.slice(i, i + 2).map(each));
    for (const d of done) {
      if (d.status === "fulfilled") ok++;
      else errors.push(d.reason instanceof Error ? d.reason.message : String(d.reason));
    }
  }
  if (errors.length > 0) throw new BulkError(i18next.t("bulk.partial", { ok, failed: errors.length, error: errors[0] }), ok > 0);
  toast.success(i18next.t("bulk.done", { count: ok }));
}
