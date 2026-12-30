-- How a release reaches its providers: their endpoints, headers, options and
-- proxies as they were published, sealed together. Empty for a release made
-- before this column, whose providers must still be as they were.
ALTER TABLE gateway_releases ADD COLUMN connections text NOT NULL DEFAULT '';

-- What a gateway reports beside its revision: the newest release schema it
-- reads, and why it is degraded. reported_by is the process that wrote them,
-- so that an older one that takes the node over, and leaves them alone,
-- counts as one that reports nothing.
ALTER TABLE gateway_nodes
    ADD COLUMN release_schema integer NOT NULL DEFAULT 1,
    ADD COLUMN reason text NOT NULL DEFAULT '',
    ADD COLUMN reported_by uuid;

-- The addresses a provider had, live or published, with a credential, beside
-- the one it has now: a release may send the credential there. secret is the
-- SHA-256 of the sealed secret the row is about, so that a row says nothing
-- of a secret that replaced it.
CREATE TABLE credential_addresses (
    credential_id uuid NOT NULL REFERENCES provider_credentials (id) ON DELETE CASCADE,
    address text NOT NULL,
    secret text NOT NULL,
    PRIMARY KEY (credential_id, address)
);
