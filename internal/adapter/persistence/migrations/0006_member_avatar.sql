-- A member's avatar: the picture as a data: URL, or empty.
ALTER TABLE members ADD COLUMN IF NOT EXISTS avatar TEXT NOT NULL DEFAULT '' CHECK (length(avatar) <= 98304);
