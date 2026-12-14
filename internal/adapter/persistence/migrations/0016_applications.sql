-- One security boundary per schema. A new schema is claimed on first use.
CREATE TABLE workspace (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    kind text CHECK (kind IN ('personal','team')),
    revision bigint NOT NULL DEFAULT 0
);
INSERT INTO workspace (kind) SELECT CASE WHEN EXISTS (SELECT FROM members)
    OR EXISTS (SELECT FROM providers) OR EXISTS (SELECT FROM routes) THEN 'team' END;

CREATE TABLE applications (
    id uuid PRIMARY KEY,
    name text NOT NULL,
    disabled boolean NOT NULL DEFAULT false,
    allowed jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(allowed) = 'array'),
    ward_issuer text NOT NULL DEFAULT '',
    ward_app_id text NOT NULL DEFAULT '',
    revision bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((ward_issuer = '') = (ward_app_id = ''))
);
CREATE UNIQUE INDEX application_names ON applications (lower(name));
CREATE UNIQUE INDEX application_ward ON applications (ward_issuer,ward_app_id) WHERE ward_issuer <> '';
INSERT INTO applications (id,name,allowed) VALUES ('00000000-0000-4000-8000-000000000001','default','["*"]');

ALTER TABLE keys ADD COLUMN application_id uuid NOT NULL DEFAULT '00000000-0000-4000-8000-000000000001'
    REFERENCES applications (id) ON DELETE RESTRICT,
    ADD COLUMN deny_all boolean NOT NULL DEFAULT false;
CREATE INDEX keys_application ON keys (application_id);
-- Historical traffic has no reliable application identity.
ALTER TABLE usage_logs ADD COLUMN application_id uuid;
CREATE INDEX usage_logs_application ON usage_logs (application_id,created_at);
