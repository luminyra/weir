CREATE TABLE console_passwords (
    member_id UUID PRIMARY KEY REFERENCES members(id) ON DELETE CASCADE,
    salt BYTEA NOT NULL,
    digest BYTEA NOT NULL
);
CREATE TABLE console_sessions (
    digest BYTEA PRIMARY KEY,
    member_id UUID NOT NULL REFERENCES console_passwords(member_id) ON DELETE CASCADE,
    member_version TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX console_sessions_member ON console_sessions(member_id);
CREATE INDEX console_sessions_expiry ON console_sessions(expires_at);
