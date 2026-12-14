-- How a sticky route keeps a session: on the target whose prompt cache
-- is warm (auto), on one target by hashing (session), or not at all.
ALTER TABLE routes ADD COLUMN stickiness TEXT NOT NULL DEFAULT 'auto' CHECK (stickiness IN ('auto', 'session', 'off'));
UPDATE routes SET stickiness = 'off' WHERE NOT sticky;

-- The target and credential that last served a session of an auto
-- sticky route, shared when gateway.share_sessions is on. The key is a
-- hash of the route, the API key and the session.
CREATE TABLE session_affinity (
    key    TEXT PRIMARY KEY,
    target TEXT NOT NULL,
    until  TIMESTAMPTZ NOT NULL
);
CREATE INDEX session_affinity_until ON session_affinity (until);
