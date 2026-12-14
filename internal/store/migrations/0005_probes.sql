-- Who turned a provider off: 'auto' when it refused its credential, which
-- the prober may undo once it works again, or 'admin'.
ALTER TABLE providers ADD COLUMN disabled_by TEXT NOT NULL DEFAULT '';
UPDATE providers SET disabled_by = CASE
    WHEN disabled_reason LIKE 'upstream refused the credential%' THEN 'auto' ELSE 'admin' END
WHERE disabled;
-- Providers the prober leaves alone.
ALTER TABLE providers ADD COLUMN no_probe BOOLEAN NOT NULL DEFAULT false;
