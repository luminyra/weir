-- State the instances of a deployment share.

-- Targets cooling down after an upstream rate limit or overload. A row
-- whose until has passed means nothing and is swept.
CREATE TABLE target_cooldowns (
    target     TEXT PRIMARY KEY,
    until      TIMESTAMPTZ NOT NULL,
    rate_limit BOOLEAN NOT NULL DEFAULT false
);

-- The keys' request rate counters, as resil's SQLCounterStore keeps them.
CREATE TABLE rate_counters (
    counter_key TEXT PRIMARY KEY,
    total       BIGINT NOT NULL,
    expires_ms  BIGINT NOT NULL
);
