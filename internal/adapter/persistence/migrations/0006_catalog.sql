-- Public model catalogs as last synced: models.dev's metadata and
-- LiteLLM's prices. A failed sync records its error and keeps the data.
CREATE TABLE catalog_sources (
    source     TEXT PRIMARY KEY,
    url        TEXT NOT NULL DEFAULT '',
    data       JSONB,
    models     INTEGER NOT NULL DEFAULT 0,
    synced_at  TIMESTAMPTZ,
    checked_at TIMESTAMPTZ NOT NULL,
    error      TEXT NOT NULL DEFAULT ''
);
