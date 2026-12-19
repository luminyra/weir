-- Credential pacing: the least time between the starts of two upstream
-- model calls on a credential, and between two calls of the vendor's own
-- search API that weir makes for web search, across instances. Each
-- credential's next free start is kept per kind ('model', 'search').
-- Routes may queue long enough to wait for a paced credential.
ALTER TABLE provider_credentials
	ADD COLUMN min_interval_ms INTEGER NOT NULL DEFAULT 0 CHECK (min_interval_ms BETWEEN 0 AND 3600000),
	ADD COLUMN search_min_interval_ms INTEGER NOT NULL DEFAULT 0 CHECK (search_min_interval_ms BETWEEN 0 AND 3600000);
CREATE TABLE credential_pace (
	credential_id UUID NOT NULL REFERENCES provider_credentials (id) ON DELETE CASCADE,
	kind TEXT NOT NULL CHECK (kind IN ('model', 'search')),
	next_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (credential_id, kind)
);
ALTER TABLE routes DROP CONSTRAINT routes_queue_wait_ms_check;
ALTER TABLE routes ADD CONSTRAINT routes_queue_wait_ms_check CHECK (queue_wait_ms BETWEEN 0 AND 600000);
