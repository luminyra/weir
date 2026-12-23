import { Segmented } from "@luminyra/console/segmented";
import { Button } from "@luminyra/console/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@luminyra/console/ui/dropdown-menu";
import { cn } from "cn";
import { ChevronDown, Plus, Trash2 } from "lucide-react";
import { type ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { KVEditor } from "@/components/kv-editor";
import { TagInput } from "@/components/tag-input";
import { type Action, actions, blankRule, dialects, type RuleDraft, type RuleErrors, templates } from "@/lib/rewrite";

// RewriteEditor edits a route's or a provider's rewrite rules as cards:
// what each rule applies to, then the changes it makes, each added from
// a menu so that a rule shows only what it does. Templates start the
// common ones. errors, from validateRules, marks the rows that are wrong.
export function RewriteEditor({ value, onChange, errors }: { value: RuleDraft[]; onChange: (rules: RuleDraft[]) => void; errors?: RuleErrors }) {
  const { t } = useTranslation();
  const messages = errors && Object.fromEntries(Object.entries(errors).map(([id, key]) => [id, t(key)]));
  const set = (i: number, patch: Partial<RuleDraft>) => onChange(value.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  return (
    <div className="flex flex-col gap-3">
      {value.length === 0 && <p className="rounded-xl border border-dashed px-4 py-6 text-center text-sm text-muted-foreground">{t("rewrite.none")}</p>}
      {value.map((r, i) => (
        <div key={r.id} className="flex flex-col gap-4 rounded-xl border bg-muted/30 p-4">
          <div className="flex items-center justify-between gap-2">
            <span className="text-sm font-medium">{t("rewrite.rule", { n: i + 1 })}</span>
            <Button type="button" variant="ghost" size="icon-sm" aria-label={t("rewrite.removeRule")} onClick={() => onChange(value.filter((_, j) => j !== i))}>
              <Trash2 />
            </Button>
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <Labeled label={t("rewrite.models")} hint={t("rewrite.modelsHint")}>
              <TagInput value={r.models} mono placeholder="claude-*" onChange={(models) => set(i, { models })} />
            </Labeled>
            <Labeled label={t("rewrite.dialects")} hint={t("rewrite.dialectsHint")}>
              <div className="flex flex-wrap gap-1.5">
                {dialects.map((d) => {
                  const on = r.dialects.includes(d);
                  return (
                    <button
                      key={d}
                      type="button"
                      aria-pressed={on}
                      onClick={() => set(i, { dialects: on ? r.dialects.filter((x) => x !== d) : [...r.dialects, d] })}
                      className={cn("h-8 rounded-lg border px-2.5 text-xs font-medium outline-ring transition-colors focus-visible:outline-2", on ? "border-primary bg-brand-wash text-foreground" : "text-muted-foreground hover:bg-muted hover:text-foreground")}
                    >
                      {d}
                    </button>
                  );
                })}
              </div>
            </Labeled>
          </div>
          {r.shown.map((a) => (
            <ActionBlock key={a} action={a} rule={r} errors={messages} onChange={(patch) => set(i, patch)} onRemove={() => set(i, { shown: r.shown.filter((x) => x !== a), ...cleared(a) })} />
          ))}
          {r.shown.length < actions.length && (
            <DropdownMenu>
              <DropdownMenuTrigger render={<Button type="button" size="sm" variant="outline" className="self-start" />}>
                <Plus />
                {t("rewrite.addChange")}
                <ChevronDown />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start" className="min-w-64">
                {actions
                  .filter((a) => !r.shown.includes(a))
                  .map((a) => (
                    <DropdownMenuItem key={a} onClick={() => set(i, { shown: actions.filter((x) => x === a || r.shown.includes(x)) })} className="flex-col items-start gap-0">
                      <span className="font-medium">{t(`rewrite.actions.${a}`)}</span>
                      <span className="text-xs text-muted-foreground">{t(`rewrite.actionHints.${a}`)}</span>
                    </DropdownMenuItem>
                  ))}
              </DropdownMenuContent>
            </DropdownMenu>
          )}
        </div>
      ))}
      <div className="flex flex-wrap gap-2">
        <Button type="button" size="sm" variant="outline" onClick={() => onChange([...value, blankRule()])}>
          <Plus />
          {t("rewrite.addRule")}
        </Button>
        <DropdownMenu>
          <DropdownMenuTrigger render={<Button type="button" size="sm" variant="ghost" />}>
            {t("rewrite.fromTemplate")}
            <ChevronDown />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="min-w-64">
            {(Object.entries(templates) as [keyof typeof templates, () => RuleDraft][]).map(([k, make]) => (
              <DropdownMenuItem key={k} onClick={() => onChange([...value, make()])}>
                {t(`rewrite.templates.${k}`)}
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </div>
  );
}

const cleared = (a: Action): Partial<RuleDraft> => (a === "remove" ? { remove: "" } : a === "autoCache" ? { autoCache: "" } : { [a]: [] });

function ActionBlock({ action, rule, errors, onChange, onRemove }: { action: Action; rule: RuleDraft; errors?: Record<string, string>; onChange: (patch: Partial<RuleDraft>) => void; onRemove: () => void }) {
  const { t } = useTranslation();
  let body: ReactNode;
  switch (action) {
    case "remove":
      body = <TagInput value={rule.remove} mono placeholder="parallel_tool_calls" suggestions={["parallel_tool_calls", "service_tier", "temperature", "top_p", "frequency_penalty", "presence_penalty", "logprobs", "user", "metadata"].map((v) => ({ value: v }))} onChange={(remove) => onChange({ remove })} />;
      break;
    case "autoCache":
      body = (
        <Segmented
          label={t("rewrite.actions.autoCache")}
          value={rule.autoCache || undefined}
          onChange={(v) => onChange({ autoCache: v })}
          items={[
            { value: "on", label: t("common.on") },
            { value: "off", label: t("common.off") },
          ]}
        />
      );
      break;
    case "cap":
      body = <KVEditor rows={rule.cap} onChange={(cap) => onChange({ cap })} keyLabel={t("rewrite.member")} valueLabel={t("rewrite.limit")} keyPlaceholder="max_tokens" valuePlaceholder="32000" numeric errors={errors} addLabel={t("rewrite.addMember")} />;
      break;
    case "headers":
      body = <KVEditor rows={rule.headers} onChange={(headers) => onChange({ headers })} keyLabel={t("rewrite.header")} valueLabel={t("rewrite.value")} keyPlaceholder="X-Team" valuePlaceholder={t("rewrite.headerEmpty")} addLabel={t("rewrite.addHeader")} />;
      break;
    default:
      body = <KVEditor rows={rule[action]} onChange={(rows) => onChange({ [action]: rows })} keyLabel={t("rewrite.member")} valueLabel={t("rewrite.value")} keyPlaceholder="thinking.budget_tokens" valuePlaceholder='8000, true, "text", {"type":"enabled"}' addLabel={t("rewrite.addMember")} />;
  }
  return (
    <div className="flex flex-col gap-2 border-t pt-4">
      <div className="flex items-start justify-between gap-2">
        <div>
          <p className="text-sm font-medium">{t(`rewrite.actions.${action}`)}</p>
          <p className="text-xs text-muted-foreground">{t(`rewrite.actionHints.${action}`)}</p>
        </div>
        <Button type="button" variant="ghost" size="xs" className="text-muted-foreground" onClick={onRemove}>
          {t("common.remove")}
        </Button>
      </div>
      {body}
    </div>
  );
}

function Labeled({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1.5">
      <span className="text-sm font-medium">{label}</span>
      {children}
      {hint && <span className="text-xs text-muted-foreground">{hint}</span>}
    </div>
  );
}
