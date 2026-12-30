-- The ward user who owns the machine that a member stands for, and empty for
-- others: ward gives a machine no token once it lets its owner in no more.
ALTER TABLE members ADD COLUMN ward_owner_id TEXT NOT NULL DEFAULT '';

CREATE INDEX members_ward_owner ON members (ward_app_id, ward_owner_id) WHERE ward_owner_id <> '';
