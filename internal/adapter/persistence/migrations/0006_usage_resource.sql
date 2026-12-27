-- An application's resource is independent of the client's session.
ALTER TABLE usage_logs ADD COLUMN resource TEXT COLLATE "C" NOT NULL DEFAULT '';
