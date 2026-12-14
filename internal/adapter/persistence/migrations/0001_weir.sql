-- weir: members, keys, providers, routes and usage.

CREATE TABLE members (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	email TEXT NOT NULL DEFAULT '',
	role TEXT NOT NULL CHECK (role IN ('admin', 'member')),
	disabled BOOLEAN NOT NULL DEFAULT FALSE,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX members_name ON members (lower(name));

CREATE TABLE projects (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX projects_name ON projects (lower(name));

-- API keys. id is the key's public part; only the SHA-256 of the whole key
-- is kept.
CREATE TABLE keys (
	id TEXT PRIMARY KEY,
	hash BYTEA NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	member_id UUID NOT NULL REFERENCES members (id) ON DELETE CASCADE,
	project_id UUID REFERENCES projects (id) ON DELETE SET NULL,
	admin BOOLEAN NOT NULL DEFAULT FALSE,
	allowed JSONB NOT NULL DEFAULT '[]',
	rpm INTEGER NOT NULL DEFAULT 0,
	expires_at TIMESTAMPTZ,
	revoked_at TIMESTAMPTZ,
	last_used_at TIMESTAMPTZ,
	created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX keys_member ON keys (member_id);

-- Upstream accounts. credential is sealed with AES-256-GCM (wenc1:...).
CREATE TABLE providers (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	preset TEXT NOT NULL DEFAULT '',
	endpoints JSONB NOT NULL DEFAULT '{}',
	credential TEXT NOT NULL DEFAULT '',
	headers JSONB NOT NULL DEFAULT '{}',
	proxy TEXT NOT NULL DEFAULT '',
	disabled BOOLEAN NOT NULL DEFAULT FALSE,
	disabled_reason TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX providers_name ON providers (lower(name));

-- Model names that clients ask for, with the provider models behind them.
CREATE TABLE routes (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	strategy TEXT NOT NULL CHECK (strategy IN ('priority', 'weighted')),
	sticky BOOLEAN NOT NULL DEFAULT TRUE,
	targets JSONB NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX routes_name ON routes (lower(name));

-- Upstream models with a price that overrides the configured catalogs.
CREATE TABLE models (
	name TEXT PRIMARY KEY,
	price JSONB,
	context_window INTEGER NOT NULL DEFAULT 0,
	updated_at TIMESTAMPTZ NOT NULL
);

-- Spending limits of keys, members and projects, enforced by toll/budget.
CREATE TABLE budgets (
	subject TEXT PRIMARY KEY,
	limits JSONB NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);

-- One row per request, partitioned by month.
CREATE TABLE usage_logs (
	id UUID NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	request_id TEXT NOT NULL DEFAULT '',
	member_id UUID,
	key_id TEXT NOT NULL DEFAULT '',
	project_id UUID,
	route TEXT NOT NULL DEFAULT '',
	provider TEXT NOT NULL DEFAULT '',
	upstream_model TEXT NOT NULL DEFAULT '',
	client_dialect TEXT NOT NULL DEFAULT '',
	upstream_dialect TEXT NOT NULL DEFAULT '',
	stream BOOLEAN NOT NULL DEFAULT FALSE,
	status INTEGER NOT NULL,
	error_kind TEXT NOT NULL DEFAULT '',
	attempts INTEGER NOT NULL DEFAULT 0,
	input_tokens BIGINT NOT NULL DEFAULT 0,
	cache_read_tokens BIGINT NOT NULL DEFAULT 0,
	cache_write_5m_tokens BIGINT NOT NULL DEFAULT 0,
	cache_write_1h_tokens BIGINT NOT NULL DEFAULT 0,
	output_tokens BIGINT NOT NULL DEFAULT 0,
	reasoning_tokens BIGINT NOT NULL DEFAULT 0,
	cost BIGINT NOT NULL DEFAULT 0,
	unpriced BOOLEAN NOT NULL DEFAULT FALSE,
	ttft_ms INTEGER NOT NULL DEFAULT 0,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	client_ip TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (created_at, id)
) PARTITION BY RANGE (created_at);
CREATE TABLE usage_logs_default PARTITION OF usage_logs DEFAULT;
CREATE INDEX usage_logs_member ON usage_logs (member_id, created_at);
CREATE INDEX usage_logs_project ON usage_logs (project_id, created_at);

-- Creates the monthly partitions of usage_logs from this month to ahead
-- months later, in UTC, and returns how many it created.
CREATE FUNCTION weir_ensure_usage_partitions(ahead INTEGER) RETURNS INTEGER
LANGUAGE plpgsql AS $$
DECLARE
	first TIMESTAMP := date_trunc('month', now() AT TIME ZONE 'UTC');
	created INTEGER := 0;
	part TEXT;
BEGIN
	FOR i IN 0..ahead LOOP
		part := 'usage_logs_' || to_char(first + make_interval(months => i), 'YYYYMM');
		IF to_regclass(quote_ident(part)) IS NULL THEN
			EXECUTE format('CREATE TABLE %I PARTITION OF usage_logs FOR VALUES FROM (%L) TO (%L)',
				part,
				(first + make_interval(months => i)) AT TIME ZONE 'UTC',
				(first + make_interval(months => i + 1)) AT TIME ZONE 'UTC');
			created := created + 1;
		END IF;
	END LOOP;
	RETURN created;
END
$$;

SELECT weir_ensure_usage_partitions(2);

CREATE TABLE audit_log (
	id UUID PRIMARY KEY,
	created_at TIMESTAMPTZ NOT NULL,
	actor_key_id TEXT NOT NULL DEFAULT '',
	actor_member_id UUID,
	action TEXT NOT NULL,
	resource TEXT NOT NULL,
	resource_id TEXT NOT NULL DEFAULT '',
	detail JSONB NOT NULL DEFAULT '{}'
);
CREATE INDEX audit_log_created ON audit_log (created_at);
