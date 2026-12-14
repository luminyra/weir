-- Webhooks that alerts go to. The URL, which often carries a bot's
-- credential, and the secret are sealed.
CREATE TABLE alert_endpoints (
    id         UUID PRIMARY KEY,
    name       TEXT NOT NULL,
    url        TEXT NOT NULL,
    format     TEXT NOT NULL,
    secret     TEXT NOT NULL DEFAULT '',
    events     JSONB NOT NULL DEFAULT '[]',
    disabled   BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX alert_endpoints_name ON alert_endpoints (lower(name));

-- Alerts already sent once, such as a budget threshold within a window.
CREATE TABLE alert_claims (
    claim_key  TEXT PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
