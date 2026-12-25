-- The audit log is read a page at a time, newest first, by who made a change,
-- what they did or what they did it to. A mix of these reads the index of one
-- and checks the rest.
CREATE INDEX audit_log_actor ON audit_log (actor_member_id, created_at);
CREATE INDEX audit_log_action ON audit_log (action, created_at);
CREATE INDEX audit_log_resource ON audit_log (resource, created_at);
