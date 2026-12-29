CREATE TABLE gateway_releases (
    revision bigint PRIMARY KEY CHECK (revision > 0),
    source bigint NOT NULL CHECK (source >= 0 AND source < revision),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    routes integer NOT NULL,
    providers integer NOT NULL,
    snapshot bytea NOT NULL
);

CREATE TABLE gateway_nodes (
    id text PRIMARY KEY,
    owner uuid,
    version text NOT NULL,
    revision bigint NOT NULL,
    draining boolean NOT NULL DEFAULT false,
    applied_drain boolean NOT NULL,
    inflight bigint NOT NULL,
    requests bigint NOT NULL,
    seen_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    error boolean NOT NULL
);
CREATE INDEX gateway_nodes_seen ON gateway_nodes (seen_at);
