-- How to read what a provider's credentials have left, and the quota
-- strategy.
ALTER TABLE providers ADD COLUMN quota JSONB;
ALTER TABLE routes DROP CONSTRAINT routes_strategy_check;
ALTER TABLE routes ADD CONSTRAINT routes_strategy_check CHECK (strategy IN ('priority', 'weighted', 'fastest', 'quota'));

-- The last quota read of each credential, or of a provider without
-- credentials under the provider's ID.
CREATE TABLE provider_quotas (
    credential_id UUID PRIMARY KEY,
    provider_id   UUID NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    windows       JSONB NOT NULL DEFAULT '[]',
    balance       DOUBLE PRECISION,
    currency      TEXT NOT NULL DEFAULT '',
    available     BOOLEAN,
    read_at       TIMESTAMPTZ,
    error         TEXT NOT NULL DEFAULT '',
    error_at      TIMESTAMPTZ
);
CREATE INDEX provider_quotas_provider ON provider_quotas (provider_id);
