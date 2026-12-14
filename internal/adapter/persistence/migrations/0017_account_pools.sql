CREATE TABLE personal_settings (
    singleton boolean PRIMARY KEY REFERENCES workspace(singleton),
    owner_id uuid NOT NULL REFERENCES members(id),
    key_id text NOT NULL REFERENCES keys(id),
    models jsonb NOT NULL CHECK (jsonb_typeof(models) = 'array'),
    revision bigint NOT NULL
);
CREATE TABLE subscription_accounts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id uuid NOT NULL REFERENCES members(id),
    provider text NOT NULL,
    profile text NOT NULL,
    last_reading jsonb,
    UNIQUE (owner_id,provider,profile),
    UNIQUE (owner_id,provider,id)
);
CREATE TABLE account_pools (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id uuid NOT NULL REFERENCES members(id),
    provider text NOT NULL,
    name text NOT NULL DEFAULT 'default',
    UNIQUE (owner_id,provider,name),
    UNIQUE (owner_id,provider,id)
);
CREATE TABLE pool_members (
    owner_id uuid NOT NULL,
    provider text NOT NULL,
    pool_id uuid NOT NULL,
    account_id uuid NOT NULL,
    position integer NOT NULL CHECK (position >= 0),
    PRIMARY KEY(pool_id,account_id),
    UNIQUE(pool_id,position),
    FOREIGN KEY(owner_id,provider,account_id) REFERENCES subscription_accounts(owner_id,provider,id),
    FOREIGN KEY(owner_id,provider,pool_id) REFERENCES account_pools(owner_id,provider,id) ON DELETE CASCADE
);
