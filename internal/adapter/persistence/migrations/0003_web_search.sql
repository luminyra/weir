-- Web search: the searches a provider ran for a request, priced at the
-- model's web_search_calls rate; how a provider serves a request that
-- asks to search (mode, adapter and options); and a route's override of
-- its providers' mode.
ALTER TABLE usage_logs ADD COLUMN web_search_calls BIGINT NOT NULL DEFAULT 0;
ALTER TABLE providers ADD COLUMN web_search JSONB;
ALTER TABLE routes ADD COLUMN web_search TEXT NOT NULL DEFAULT ''
	CHECK (web_search IN ('', 'native', 'off', 'reject'));
