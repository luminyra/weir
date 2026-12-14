-- A provider's key pool: several credentials, each sealed with
-- AES-256-GCM for its own ID, with its own weight and disabled state.
CREATE TABLE provider_credentials (
    id              UUID PRIMARY KEY,
    provider_id     UUID NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    label           TEXT NOT NULL,
    secret          TEXT NOT NULL,
    weight          INTEGER NOT NULL DEFAULT 0,
    disabled        BOOLEAN NOT NULL DEFAULT false,
    disabled_reason TEXT NOT NULL DEFAULT '',
    disabled_by     TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX provider_credentials_label ON provider_credentials (provider_id, lower(label));

-- Each provider's single credential becomes the first of its pool. It
-- keeps the provider's ID, which its sealed value is bound to.
INSERT INTO provider_credentials (id, provider_id, label, secret, created_at, updated_at)
SELECT id, id, 'default', credential, created_at, updated_at FROM providers WHERE credential <> '';

-- A provider turned off for a refused credential: now the credential is.
UPDATE provider_credentials c SET disabled = true, disabled_reason = p.disabled_reason, disabled_by = 'auto'
FROM providers p WHERE c.id = p.id AND p.disabled AND p.disabled_by = 'auto';
UPDATE providers SET disabled = false, disabled_reason = '', disabled_by = ''
WHERE disabled AND disabled_by = 'auto' AND credential <> '';

ALTER TABLE providers DROP COLUMN credential;

-- The credential that served a request, by label.
ALTER TABLE usage_logs ADD COLUMN credential TEXT NOT NULL DEFAULT '';
