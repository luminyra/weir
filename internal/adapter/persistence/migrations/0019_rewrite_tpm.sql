-- Rewrite rules of routes and providers, which change the requests
-- weir sends upstream, and each key's tokens per minute.
ALTER TABLE providers ADD COLUMN rewrite JSONB NOT NULL DEFAULT '[]';
ALTER TABLE routes ADD COLUMN rewrite JSONB NOT NULL DEFAULT '[]';
ALTER TABLE keys ADD COLUMN tpm INTEGER NOT NULL DEFAULT 0 CHECK (tpm >= 0);
