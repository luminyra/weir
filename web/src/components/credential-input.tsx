import { Segmented } from "@luminyra/console/segmented";
import { Input } from "@luminyra/console/ui/input";
import { FileUp } from "lucide-react";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";

// serviceAccount reads what a Google service account key file says about
// itself, or undefined when the text is not one.
export function serviceAccount(text: string): { email: string; project: string } | undefined {
  try {
    const v = JSON.parse(text) as Record<string, unknown>;
    if (v.type !== "service_account" || typeof v.private_key !== "string") return undefined;
    return { email: String(v.client_email ?? ""), project: String(v.project_id ?? "") };
  } catch {
    return undefined;
  }
}

// CredentialInput takes a provider's secret in the shape its platform
// wants: an API key; for Vertex AI a service account key file, picked
// or dropped, or an access token; for Bedrock an access key ID and
// secret, with a session token for temporary credentials, or an API key.
// The value is the one string weir stores.
export function CredentialInput({ platform, id, value, onChange, invalid }: { platform?: string; id?: string; value: string; onChange: (value: string) => void; invalid?: boolean }) {
  if (platform === "vertex") return <VertexKey id={id} value={value} onChange={onChange} invalid={invalid} />;
  if (platform === "bedrock") return <BedrockKey id={id} value={value} onChange={onChange} />;
  return <Input id={id} value={value} aria-invalid={invalid} type="password" autoComplete="off" onChange={(e) => onChange(e.target.value)} />;
}

function VertexKey({ id, value, onChange, invalid }: { id?: string; value: string; onChange: (v: string) => void; invalid?: boolean }) {
  const { t } = useTranslation();
  const file = useRef<HTMLInputElement>(null);
  const [mode, setMode] = useState<"file" | "token">(value && !value.trim().startsWith("{") ? "token" : "file");
  const [error, setError] = useState("");
  const [over, setOver] = useState(false);
  const sa = serviceAccount(value);
  const read = async (f: File) => {
    const text = await f.text();
    if (serviceAccount(text)) {
      setError("");
      onChange(text);
    } else setError(t("credential.notServiceAccount"));
  };
  return (
    <div className="flex flex-col gap-2">
      <Segmented
        label={t("credential.kind")}
        value={mode}
        onChange={(m) => {
          setMode(m);
          onChange("");
          setError("");
        }}
        items={[
          { value: "file", label: t("credential.serviceAccount") },
          { value: "token", label: t("credential.accessToken") },
        ]}
      />
      {mode === "token" ? (
        <Input id={id} value={value} aria-invalid={invalid} type="password" autoComplete="off" placeholder="ya29...." onChange={(e) => onChange(e.target.value)} />
      ) : (
        <button
          id={id}
          type="button"
          aria-invalid={invalid}
          onClick={() => file.current?.click()}
          onDragOver={(e) => {
            e.preventDefault();
            setOver(true);
          }}
          onDragLeave={() => setOver(false)}
          onDrop={(e) => {
            e.preventDefault();
            setOver(false);
            const f = e.dataTransfer.files[0];
            if (f) void read(f);
          }}
          className={`flex flex-col items-center gap-1.5 rounded-xl border border-dashed px-4 py-6 text-center outline-ring transition-colors focus-visible:outline-2 ${over ? "border-primary bg-brand-wash/60" : "hover:bg-muted/50"} ${invalid ? "border-destructive" : ""}`}
        >
          <FileUp className="size-5 text-muted-foreground" aria-hidden="true" />
          {sa ? (
            <>
              <span className="text-sm font-medium">{sa.email}</span>
              <span className="text-xs text-muted-foreground">{t("credential.project", { project: sa.project })} · {t("credential.replace")}</span>
            </>
          ) : (
            <>
              <span className="text-sm font-medium">{t("credential.pick")}</span>
              <span className="text-xs text-muted-foreground">{t("credential.pickHint")}</span>
            </>
          )}
        </button>
      )}
      <input
        ref={file}
        type="file"
        accept="application/json,.json"
        className="hidden"
        onChange={(e) => {
          const f = e.target.files?.[0];
          if (f) void read(f);
          e.target.value = "";
        }}
      />
      {error && <p className="text-sm text-destructive">{error}</p>}
    </div>
  );
}

function BedrockKey({ id, value, onChange }: { id?: string; value: string; onChange: (v: string) => void }) {
  const { t } = useTranslation();
  const parts = value.split(":");
  const [mode, setMode] = useState<"keys" | "api">(value && parts.length < 2 ? "api" : "keys");
  const [keyId = "", secret = "", session = ""] = parts;
  const join = (a: string, b: string, c: string) => onChange(a || b || c ? [a.trim(), b.trim(), ...(c.trim() ? [c.trim()] : [])].join(":") : "");
  return (
    <div className="flex flex-col gap-2">
      <Segmented
        label={t("credential.kind")}
        value={mode}
        onChange={(m) => {
          setMode(m);
          onChange("");
        }}
        items={[
          { value: "keys", label: t("credential.accessKeys") },
          { value: "api", label: t("credential.bedrockApiKey") },
        ]}
      />
      {mode === "api" ? (
        <Input id={id} value={value} type="password" autoComplete="off" onChange={(e) => onChange(e.target.value)} />
      ) : (
        <div className="grid gap-2">
          <Input id={id} aria-label={t("credential.accessKeyId")} value={keyId} placeholder={t("credential.accessKeyIdPlaceholder")} autoComplete="off" spellCheck={false} className="font-mono text-[13px]" onChange={(e) => join(e.target.value, secret, session)} />
          <Input aria-label={t("credential.secretAccessKey")} value={secret} placeholder={t("credential.secretAccessKey")} type="password" autoComplete="off" onChange={(e) => join(keyId, e.target.value, session)} />
          <Input aria-label={t("credential.sessionTokenLabel")} value={session} placeholder={t("credential.sessionToken")} type="password" autoComplete="off" onChange={(e) => join(keyId, secret, e.target.value)} />
        </div>
      )}
    </div>
  );
}
