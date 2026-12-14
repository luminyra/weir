-- Cloud platform options of a provider, such as a Vertex AI region and
-- project or an Azure OpenAI resource and API version.
ALTER TABLE providers ADD COLUMN options JSONB NOT NULL DEFAULT '{}';
