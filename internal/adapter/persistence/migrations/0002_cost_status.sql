-- How far the cost of a request can be trusted: exact is what the provider
-- reported or bills by, estimated what weir counted itself, and unknown a
-- request the provider may bill for though weir cannot tell how much.
ALTER TABLE usage_logs ADD COLUMN cost_status TEXT NOT NULL DEFAULT 'exact'
	CHECK (cost_status IN ('exact', 'estimated', 'unknown'));

-- An estimate that misses reasoning nobody counted.
ALTER TABLE usage_logs ADD COLUMN cost_may_be_low BOOLEAN NOT NULL DEFAULT FALSE;

-- Requests logged before broke off without an estimate, or had no full
-- price.
UPDATE usage_logs SET cost_status = CASE WHEN cost > 0 THEN 'estimated' ELSE 'unknown' END
WHERE unpriced OR (attempts > 0 AND error_kind IN ('canceled', 'stream', 'uncertain', 'upstream_read',
	'upstream_response', 'response_too_large', 'credential_lease_lost'));
