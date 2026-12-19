-- Named upstream proxies that providers use by ID. The password is
-- sealed like a credential's secret; check_result holds the last test.
CREATE TABLE IF NOT EXISTS proxies (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	url TEXT NOT NULL,
	username TEXT NOT NULL DEFAULT '',
	password TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	check_result JSONB,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS proxies_name ON proxies (lower(name));

-- proxy_id names a pool proxy instead of proxy; one in use cannot be deleted.
ALTER TABLE providers ADD COLUMN IF NOT EXISTS proxy_id UUID REFERENCES proxies (id) ON DELETE RESTRICT;
