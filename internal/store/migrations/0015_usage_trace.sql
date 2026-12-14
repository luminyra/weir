-- The W3C trace ID of the request, which ties a usage record to its
-- spans and log records.
ALTER TABLE usage_logs ADD COLUMN trace_id TEXT NOT NULL DEFAULT '';
CREATE INDEX usage_logs_trace ON usage_logs (trace_id) WHERE trace_id <> '';
