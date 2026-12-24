-- weir's schema. Until 1.0 this migration changes in place instead of
-- gaining new ones.

-- The workspace: one row whose revision every change raises, and which
-- every instance follows to reload the configuration.
CREATE TABLE workspace (
	singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
	id UUID NOT NULL UNIQUE DEFAULT gen_random_uuid(),
	revision BIGINT NOT NULL DEFAULT 0
);
INSERT INTO workspace DEFAULT VALUES;

-- Members, some of them ward's users, created on their first call.
CREATE TABLE members (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	email TEXT NOT NULL DEFAULT '',
	-- avatar is the member's picture as a data: URL, or empty.
	avatar TEXT NOT NULL DEFAULT '' CHECK (length(avatar) <= 98304),
	role TEXT NOT NULL CHECK (role IN ('admin', 'member')),
	disabled BOOLEAN NOT NULL DEFAULT FALSE,
	ward_app_id TEXT NOT NULL DEFAULT '',
	ward_user_id TEXT NOT NULL DEFAULT '',
	max_concurrency INTEGER NOT NULL DEFAULT 0 CHECK (max_concurrency >= 0),
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL,
	CHECK ((ward_app_id = '') = (ward_user_id = ''))
);
CREATE UNIQUE INDEX members_name ON members (lower(name));
CREATE UNIQUE INDEX members_ward ON members (ward_app_id, ward_user_id) WHERE ward_user_id <> '';

-- Projects, some of them standing for a ward organization.
CREATE TABLE projects (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	ward_organization_id TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX projects_name ON projects (lower(name));
CREATE UNIQUE INDEX projects_ward ON projects (ward_organization_id) WHERE ward_organization_id <> '';

-- Content policies: what weir looks for in the text of requests and
-- responses, by word lists, built-in detectors and the moderation
-- endpoint, and whether it logs, masks or blocks it.
CREATE TABLE safety_policies (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	disabled BOOLEAN NOT NULL DEFAULT FALSE,
	check_request BOOLEAN NOT NULL,
	check_response BOOLEAN NOT NULL,
	word_lists JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(word_lists) = 'array'),
	detectors JSONB NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(detectors) = 'object'),
	moderation TEXT NOT NULL DEFAULT '' CHECK (moderation IN ('', 'log', 'block')),
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX safety_policies_name ON safety_policies (lower(name));

-- Applications that keys belong to, some of them ward apps.
CREATE TABLE applications (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	disabled BOOLEAN NOT NULL DEFAULT FALSE,
	allowed JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(allowed) = 'array'),
	-- The providers the application's keys may reach, by ID; ["*"] for all.
	allowed_providers JSONB NOT NULL DEFAULT '["*"]' CHECK (jsonb_typeof(allowed_providers) = 'array'),
	max_concurrency INTEGER NOT NULL DEFAULT 0 CHECK (max_concurrency >= 0),
	-- The content policy of the application's requests; NULL for none.
	safety_policy UUID REFERENCES safety_policies (id),
	ward_issuer TEXT NOT NULL DEFAULT '',
	ward_app_id TEXT NOT NULL DEFAULT '',
	revision BIGINT NOT NULL DEFAULT 0,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
	CHECK ((ward_issuer = '') = (ward_app_id = ''))
);
CREATE UNIQUE INDEX application_names ON applications (lower(name));
CREATE UNIQUE INDEX application_ward ON applications (ward_issuer, ward_app_id) WHERE ward_issuer <> '';
INSERT INTO applications (id, name, allowed) VALUES ('00000000-0000-4000-8000-000000000001', 'default', '["*"]');

-- API keys. id is the key's public part; only the SHA-256 of the whole key
-- is kept.
CREATE TABLE keys (
	id TEXT PRIMARY KEY,
	hash BYTEA NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	member_id UUID NOT NULL REFERENCES members (id) ON DELETE CASCADE,
	project_id UUID REFERENCES projects (id) ON DELETE SET NULL,
	application_id UUID NOT NULL DEFAULT '00000000-0000-4000-8000-000000000001'
		REFERENCES applications (id) ON DELETE RESTRICT,
	admin BOOLEAN NOT NULL DEFAULT FALSE,
	-- end_users makes the key the application's own, which names the end
	-- user of each request and reads what they used.
	end_users BOOLEAN NOT NULL DEFAULT FALSE,
	allowed JSONB NOT NULL DEFAULT '[]',
	deny_all BOOLEAN NOT NULL DEFAULT FALSE,
	rpm INTEGER NOT NULL DEFAULT 0,
	tpm INTEGER NOT NULL DEFAULT 0 CHECK (tpm >= 0),
	max_concurrency INTEGER NOT NULL DEFAULT 0 CHECK (max_concurrency >= 0),
	expires_at TIMESTAMPTZ,
	revoked_at TIMESTAMPTZ,
	-- disabled refuses the key like a revoked one, but can be undone.
	disabled BOOLEAN NOT NULL DEFAULT FALSE,
	last_used_at TIMESTAMPTZ,
	created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX keys_member ON keys (member_id);
CREATE INDEX keys_application ON keys (application_id);

-- Named upstream proxies that providers use by ID. The password is
-- sealed like a credential's secret; check_result holds the last test,
-- failures the tests failed in a row, and down_since when the background
-- check found the proxy down (NULL while up or untested).
CREATE TABLE proxies (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	url TEXT NOT NULL,
	username TEXT NOT NULL DEFAULT '',
	password TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	check_result JSONB,
	failures INTEGER NOT NULL DEFAULT 0,
	down_since TIMESTAMPTZ,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX proxies_name ON proxies (lower(name));

-- Upstream accounts. options holds cloud platform settings, such as a
-- Vertex AI region and project or an Azure OpenAI resource and API
-- version. disabled_by is 'auto' when the prober turned the provider off
-- and may undo it, or 'admin'. quota says how to read what the
-- credentials have left.
CREATE TABLE providers (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	preset TEXT NOT NULL DEFAULT '',
	endpoints JSONB NOT NULL DEFAULT '{}',
	options JSONB NOT NULL DEFAULT '{}',
	headers JSONB NOT NULL DEFAULT '{}',
	proxy TEXT NOT NULL DEFAULT '',
	-- proxy_id names a pool proxy instead of proxy; one in use cannot be deleted.
	proxy_id UUID REFERENCES proxies (id) ON DELETE RESTRICT,
	rewrite JSONB NOT NULL DEFAULT '[]',
	quota JSONB,
	disabled BOOLEAN NOT NULL DEFAULT FALSE,
	disabled_reason TEXT NOT NULL DEFAULT '',
	disabled_by TEXT NOT NULL DEFAULT '',
	no_probe BOOLEAN NOT NULL DEFAULT FALSE,
	-- How the provider serves requests that ask to search the web.
	web_search JSONB,
	-- The models the provider offers, as the admin chose them.
	models JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(models) = 'array'),
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX providers_name ON providers (lower(name));

-- A provider's key pool: several credentials, each sealed with
-- AES-256-GCM for its own ID, with its own weight and disabled state.
CREATE TABLE provider_credentials (
	id UUID PRIMARY KEY,
	provider_id UUID NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
	label TEXT NOT NULL,
	secret TEXT NOT NULL,
	weight INTEGER NOT NULL DEFAULT 0,
	disabled BOOLEAN NOT NULL DEFAULT FALSE,
	disabled_reason TEXT NOT NULL DEFAULT '',
	disabled_by TEXT NOT NULL DEFAULT '',
	max_concurrency INTEGER NOT NULL DEFAULT 0 CHECK (max_concurrency >= 0),
	-- The least time between the starts of two upstream model calls on
	-- the credential, and between two calls of the vendor's search API
	-- weir makes for web search, across instances.
	min_interval_ms INTEGER NOT NULL DEFAULT 0 CHECK (min_interval_ms BETWEEN 0 AND 3600000),
	search_min_interval_ms INTEGER NOT NULL DEFAULT 0 CHECK (search_min_interval_ms BETWEEN 0 AND 3600000),
	-- price_rate multiplies the model's price for the requests the
	-- credential serves; spend_cap rests it once its spending in a window,
	-- summed from usage_logs, reaches an amount. balance is what an admin
	-- says the account had left at a moment, less what usage_logs records
	-- the credential spent since.
	price_rate TEXT NOT NULL DEFAULT '' CHECK (price_rate ~ '^([0-9]{1,4}(\.[0-9]{1,3})?)?$'),
	spend_cap JSONB CHECK (spend_cap IS NULL OR jsonb_typeof(spend_cap) = 'object'),
	balance JSONB CHECK (balance IS NULL OR jsonb_typeof(balance) = 'object'),
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX provider_credentials_label ON provider_credentials (provider_id, lower(label));

-- The last quota read of each credential, or of a provider without
-- credentials under the provider's ID.
CREATE TABLE provider_quotas (
	credential_id UUID PRIMARY KEY,
	provider_id UUID NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
	windows JSONB NOT NULL DEFAULT '[]',
	balance DOUBLE PRECISION,
	currency TEXT NOT NULL DEFAULT '',
	available BOOLEAN,
	-- estimated: the balance is an admin's balance less the spending
	-- since; low_balance alerts; plan is the subscription the vendor names.
	estimated BOOLEAN NOT NULL DEFAULT false,
	low_balance DOUBLE PRECISION,
	plan TEXT NOT NULL DEFAULT '',
	read_at TIMESTAMPTZ,
	error TEXT NOT NULL DEFAULT '',
	error_at TIMESTAMPTZ
);
CREATE INDEX provider_quotas_provider ON provider_quotas (provider_id);

-- Model names that clients ask for, with the provider models behind them.
-- kind is the API the route serves. stickiness says how a sticky route
-- keeps a session: on the target whose prompt cache is warm (auto), on one
-- target by hashing (session), or not at all.
CREATE TABLE routes (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	kind TEXT NOT NULL DEFAULT 'chat' CHECK (kind IN ('chat', 'embedding', 'rerank', 'transcription', 'speech', 'image')),
	strategy TEXT NOT NULL CHECK (strategy IN ('priority', 'weighted', 'fastest', 'quota', 'least_loaded')),
	sticky BOOLEAN NOT NULL DEFAULT TRUE,
	stickiness TEXT NOT NULL DEFAULT 'auto' CHECK (stickiness IN ('auto', 'session', 'off')),
	targets JSONB NOT NULL,
	rewrite JSONB NOT NULL DEFAULT '[]',
	-- Requests that may wait for a target's capacity, and for how long.
	queue_limit INTEGER NOT NULL DEFAULT 0 CHECK (queue_limit BETWEEN 0 AND 128),
	queue_wait_ms INTEGER NOT NULL DEFAULT 0 CHECK (queue_wait_ms BETWEEN 0 AND 600000),
	-- A route's override of its providers' web search mode.
	web_search TEXT NOT NULL DEFAULT '' CHECK (web_search IN ('', 'native', 'off', 'reject')),
	-- The content policy of the route's requests, besides the application's.
	safety_policy UUID REFERENCES safety_policies (id),
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL,
	CHECK ((queue_limit = 0) = (queue_wait_ms = 0))
);
CREATE UNIQUE INDEX routes_name ON routes (lower(name));

-- Upstream models with a price that overrides the configured catalogs.
-- max_output_tokens is what weir asks for when a request sets no limit;
-- zero leaves it to the synced catalog.
CREATE TABLE models (
	name TEXT PRIMARY KEY,
	price JSONB,
	context_window INTEGER NOT NULL DEFAULT 0,
	max_output_tokens INTEGER NOT NULL DEFAULT 0,
	updated_at TIMESTAMPTZ NOT NULL
);

-- Public model catalogs as last synced: models.dev's metadata and
-- LiteLLM's prices. A failed sync records its error and keeps the data.
CREATE TABLE catalog_sources (
	source TEXT PRIMARY KEY,
	url TEXT NOT NULL DEFAULT '',
	data JSONB,
	models INTEGER NOT NULL DEFAULT 0,
	synced_at TIMESTAMPTZ,
	checked_at TIMESTAMPTZ NOT NULL,
	error TEXT NOT NULL DEFAULT ''
);

-- Spending limits of keys, members and projects, enforced by toll/budget.
CREATE TABLE budgets (
	subject TEXT PRIMARY KEY,
	limits JSONB NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);

-- One row per request, partitioned by month. credential is the label of
-- the credential that served it; session comes from X-Session-Id,
-- Session_id or X-Claude-Code-Session-Id; trace_id is the W3C trace ID,
-- which ties the record to its spans and log records; end_user is the
-- application's own ID of its user the request was for. Speech requests
-- count audio tokens, the seconds of audio transcribed or generated, and
-- the characters spoken; image requests image tokens and the images sent
-- and generated.
CREATE TABLE usage_logs (
	id UUID NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	request_id TEXT NOT NULL DEFAULT '',
	trace_id TEXT NOT NULL DEFAULT '',
	application_id UUID,
	member_id UUID,
	key_id TEXT NOT NULL DEFAULT '',
	project_id UUID,
	session TEXT NOT NULL DEFAULT '',
	end_user TEXT COLLATE "C" NOT NULL DEFAULT '',
	route TEXT NOT NULL DEFAULT '',
	provider TEXT NOT NULL DEFAULT '',
	credential TEXT NOT NULL DEFAULT '',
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
	audio_input_tokens BIGINT NOT NULL DEFAULT 0,
	audio_output_tokens BIGINT NOT NULL DEFAULT 0,
	audio_seconds BIGINT NOT NULL DEFAULT 0,
	characters BIGINT NOT NULL DEFAULT 0,
	image_input_tokens BIGINT NOT NULL DEFAULT 0,
	image_output_tokens BIGINT NOT NULL DEFAULT 0,
	input_images BIGINT NOT NULL DEFAULT 0,
	output_images BIGINT NOT NULL DEFAULT 0,
	cost BIGINT NOT NULL DEFAULT 0,
	web_search_calls BIGINT NOT NULL DEFAULT 0,
	unpriced BOOLEAN NOT NULL DEFAULT FALSE,
	ttft_ms INTEGER NOT NULL DEFAULT 0,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	client_ip TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	-- The targets skipped or retried on the way to the one that served.
	routing_events JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(routing_events) = 'array'),
	-- What content policies found: policy, rule, stage, action and count,
	-- never the text.
	safety JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(safety) = 'array'),
	PRIMARY KEY (created_at, id)
) PARTITION BY RANGE (created_at);
CREATE TABLE usage_logs_default PARTITION OF usage_logs DEFAULT;
CREATE INDEX usage_logs_member ON usage_logs (member_id, created_at);
CREATE INDEX usage_logs_project ON usage_logs (project_id, created_at);
CREATE INDEX usage_logs_application ON usage_logs (application_id, created_at);
CREATE INDEX usage_logs_session ON usage_logs (session, created_at) WHERE session <> '';
CREATE INDEX usage_logs_trace ON usage_logs (trace_id) WHERE trace_id <> '';
-- One end user of an application over a time range, and an application's end
-- users in order, a page at a time. An entry is about 112 bytes with a UUID
-- for the end user, some 110 MB a million requests, and goes with its
-- month's partition. It is partial, so requests that name nobody add nothing
-- to it; IDs compare bytewise (COLLATE "C"), the cheapest to insert. The
-- totals are left to the table: an index that held the counts as well would
-- be several times the size.
CREATE INDEX usage_logs_end_user ON usage_logs (application_id, end_user, created_at) WHERE end_user <> '';
-- The spend of a credential is summed by provider and credential label, from
-- the index alone.
CREATE INDEX usage_logs_credential ON usage_logs (provider, credential, created_at) INCLUDE (cost) WHERE cost > 0;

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

-- State the instances of a deployment share.

-- Targets cooling down after an upstream rate limit or overload. A row
-- whose until has passed means nothing and is swept.
CREATE TABLE target_cooldowns (
	target TEXT PRIMARY KEY,
	until TIMESTAMPTZ NOT NULL,
	rate_limit BOOLEAN NOT NULL DEFAULT FALSE
);

-- Slots of requests in flight: per credential with a max_concurrency, and
-- per application, member and key with one. A slot whose expires_at has
-- passed is free and is swept.
CREATE TABLE credential_slots (
	id UUID PRIMARY KEY,
	credential_id UUID NOT NULL REFERENCES provider_credentials (id) ON DELETE CASCADE,
	expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX credential_slots_credential ON credential_slots (credential_id, expires_at);
CREATE INDEX credential_slots_expiry ON credential_slots (expires_at);
CREATE TABLE caller_slots (
	id UUID PRIMARY KEY,
	application_id UUID NOT NULL,
	member_id UUID NOT NULL,
	key_id TEXT NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX caller_slots_application ON caller_slots (application_id, expires_at);
CREATE INDEX caller_slots_member ON caller_slots (member_id, expires_at);
CREATE INDEX caller_slots_key ON caller_slots (key_id, expires_at);
CREATE INDEX caller_slots_expiry ON caller_slots (expires_at);

-- The keys' request rate counters, as resil's SQLCounterStore keeps them.
CREATE TABLE rate_counters (
	counter_key TEXT PRIMARY KEY,
	total BIGINT NOT NULL,
	expires_ms BIGINT NOT NULL
);

-- Leases on work one instance at a time does, such as probing: held by
-- an instance until it expires or the instance lets it go.
CREATE TABLE leases (
	name TEXT PRIMARY KEY,
	holder TEXT NOT NULL,
	until TIMESTAMPTZ NOT NULL
);

-- The target and credential that last served a session of an auto
-- sticky route, shared when gateway.share_sessions is on. The key is a
-- hash of the route, the API key and the session.
CREATE TABLE session_affinity (
	key TEXT PRIMARY KEY,
	target TEXT NOT NULL,
	until TIMESTAMPTZ NOT NULL
);
CREATE INDEX session_affinity_until ON session_affinity (until);

-- Webhooks that alerts go to. The URL, which often carries a bot's
-- credential, and the secret are sealed.
CREATE TABLE alert_endpoints (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	url TEXT NOT NULL,
	format TEXT NOT NULL,
	secret TEXT NOT NULL DEFAULT '',
	events JSONB NOT NULL DEFAULT '[]',
	enabled BOOLEAN NOT NULL DEFAULT FALSE,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX alert_endpoints_name ON alert_endpoints (lower(name));

-- Alerts already sent once, such as a budget threshold within a window.
CREATE TABLE alert_claims (
	claim_key TEXT PRIMARY KEY,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Console sign-in: a member's own password, and the sessions it opened.
CREATE TABLE console_passwords (
	member_id UUID PRIMARY KEY REFERENCES members (id) ON DELETE CASCADE,
	salt BYTEA NOT NULL,
	digest BYTEA NOT NULL
);
CREATE TABLE console_sessions (
	digest BYTEA PRIMARY KEY,
	member_id UUID NOT NULL REFERENCES console_passwords (member_id) ON DELETE CASCADE,
	member_version TIMESTAMPTZ NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX console_sessions_member ON console_sessions (member_id);
CREATE INDEX console_sessions_expiry ON console_sessions (expires_at);

-- Each paced credential's next free start, per kind of call.
CREATE TABLE credential_pace (
	credential_id UUID NOT NULL REFERENCES provider_credentials (id) ON DELETE CASCADE,
	kind TEXT NOT NULL CHECK (kind IN ('model', 'search')),
	next_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (credential_id, kind)
);

-- Upstream MCP servers whose tools weir offers. The token and the headers
-- are sealed.
CREATE TABLE mcp_servers (
	id UUID PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	url TEXT NOT NULL,
	enabled BOOLEAN NOT NULL DEFAULT FALSE,
	token TEXT NOT NULL DEFAULT '',
	headers TEXT NOT NULL DEFAULT '',
	timeout_ms INTEGER NOT NULL DEFAULT 0 CHECK (timeout_ms BETWEEN 0 AND 600000),
	max_result_bytes BIGINT NOT NULL DEFAULT 0 CHECK (max_result_bytes >= 0),
	rpm INTEGER NOT NULL DEFAULT 0 CHECK (rpm >= 0),
	log_arguments BOOLEAN NOT NULL DEFAULT FALSE,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE UNIQUE INDEX mcp_servers_name ON mcp_servers (lower(name));

-- Which application may use which tools of a server; ["*"] for all.
CREATE TABLE mcp_grants (
	server_id UUID NOT NULL REFERENCES mcp_servers (id) ON DELETE CASCADE,
	application_id UUID NOT NULL REFERENCES applications (id) ON DELETE CASCADE,
	tools JSONB NOT NULL CHECK (jsonb_typeof(tools) = 'array'),
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (server_id, application_id)
);
CREATE INDEX mcp_grants_application ON mcp_grants (application_id);

-- The calls of MCP tools. Arguments are kept only for servers whose
-- log_arguments is set.
CREATE TABLE mcp_calls (
	id UUID PRIMARY KEY,
	created_at TIMESTAMPTZ NOT NULL,
	application_id UUID,
	member_id UUID,
	key_id TEXT NOT NULL DEFAULT '',
	server TEXT NOT NULL DEFAULT '',
	tool TEXT NOT NULL,
	outcome TEXT NOT NULL,
	request_bytes BIGINT NOT NULL DEFAULT 0,
	result_bytes BIGINT NOT NULL DEFAULT 0,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	trace_id TEXT NOT NULL DEFAULT '',
	client_ip TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	arguments TEXT NOT NULL DEFAULT '',
	safety JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(safety) = 'array')
);
CREATE INDEX mcp_calls_created ON mcp_calls (created_at);
