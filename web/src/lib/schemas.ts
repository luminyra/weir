import i18next from "i18next";
import { z } from "zod";

// Form fields hold text as typed; these schemas check it and turn it into
// the values the API takes. Their messages follow the console's language.

// required is text that may not be blank.
export const required = z
  .string()
  .trim()
  .min(1, { error: () => i18next.t("forms.required") });

// whole is a whole number up to max, or undefined when the field is empty.
export function whole(max = 2147483647) {
  return z
    .string()
    .trim()
    .regex(/^\d*$/, { error: () => i18next.t("forms.whole") })
    .transform((v) => (v === "" ? undefined : Number(v)))
    .refine((n) => n === undefined || n <= max, { error: () => i18next.t("forms.atMost", { max }) });
}

// decimal is an amount such as a price or a limit, kept as typed: weir
// takes amounts as decimal strings.
export const decimal = z
  .string()
  .trim()
  .regex(/^(\d+(\.\d*)?|\.\d+)?$/, { error: () => i18next.t("forms.decimal") });

// json is a JSON document, parsed.
export const json = z.string().transform((text, ctx): unknown => {
  try {
    return JSON.parse(text);
  } catch (e) {
    ctx.addIssue({ code: "custom", message: i18next.t("forms.json", { error: (e as Error).message }) });
    return z.NEVER;
  }
});

// list is text of comma-separated names, as a list.
// proxy is an upstream proxy URL: http, https or socks5 with a host, or
// empty for the environment's proxy settings.
export const proxy = z
  .string()
  .trim()
  .refine((v) => {
    if (!v) return true;
    try {
      const u = new URL(v);
      return ["http:", "https:", "socks5:", "socks5h:"].includes(u.protocol) && !!u.hostname;
    } catch {
      return false;
    }
  }, { error: () => i18next.t("forms.proxy") });

export const list = z.string().transform((v) =>
  v
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean),
);
