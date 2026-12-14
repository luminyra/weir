-- The client's session, from X-Session-Id, Session_id or
-- X-Claude-Code-Session-Id.
ALTER TABLE usage_logs ADD COLUMN session TEXT NOT NULL DEFAULT '';
CREATE INDEX usage_logs_session ON usage_logs (session, created_at) WHERE session <> '';
