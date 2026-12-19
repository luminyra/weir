-- A key can be turned off and on again: a disabled key is refused like a
-- revoked one, but keeps everything else, its allowed list included.
ALTER TABLE keys ADD COLUMN disabled BOOLEAN NOT NULL DEFAULT FALSE;
