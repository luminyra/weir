-- The most output tokens a model may produce, which weir asks for when a
-- request sets no limit; zero leaves it to the synced catalog.
ALTER TABLE models ADD COLUMN max_output_tokens INTEGER NOT NULL DEFAULT 0;
