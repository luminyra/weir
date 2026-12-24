-- Applications that charge for their usage: weir stores the usage of a
-- request before the client gets the end of its answer.
ALTER TABLE applications ADD COLUMN durable_usage BOOLEAN NOT NULL DEFAULT FALSE;

-- The requests of those applications that have not ended. The instance
-- that serves one renews expires_at; one that expired was left by an
-- instance that is gone, and moves to usage_logs with an unknown cost.
CREATE TABLE usage_pending (
	id UUID PRIMARY KEY,
	application_id UUID NOT NULL,
	trace_id TEXT NOT NULL,
	-- record is the usage record as it was before the provider was called.
	record JSONB NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX usage_pending_trace ON usage_pending (trace_id);
