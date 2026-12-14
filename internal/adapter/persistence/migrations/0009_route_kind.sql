-- The API a route serves: chat, embedding or rerank.
ALTER TABLE routes ADD COLUMN kind TEXT NOT NULL DEFAULT 'chat' CHECK (kind IN ('chat', 'embedding', 'rerank'));
