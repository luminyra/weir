-- Speech routes, and what speech requests use: audio tokens, the
-- seconds of audio transcribed or generated, and the characters spoken.
ALTER TABLE routes DROP CONSTRAINT IF EXISTS routes_kind_check;
ALTER TABLE routes ADD CONSTRAINT routes_kind_check
	CHECK (kind IN ('chat', 'embedding', 'rerank', 'transcription', 'speech'));
ALTER TABLE usage_logs ADD COLUMN audio_input_tokens BIGINT NOT NULL DEFAULT 0;
ALTER TABLE usage_logs ADD COLUMN audio_output_tokens BIGINT NOT NULL DEFAULT 0;
ALTER TABLE usage_logs ADD COLUMN audio_seconds BIGINT NOT NULL DEFAULT 0;
ALTER TABLE usage_logs ADD COLUMN characters BIGINT NOT NULL DEFAULT 0;
