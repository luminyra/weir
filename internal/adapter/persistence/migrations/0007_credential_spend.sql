-- A provider's models, as the admin chose them; a credential's price
-- rate, which multiplies the model's price for the requests it serves,
-- and its spend cap, which rests it once its spending in a window, summed
-- from usage_logs, reaches an amount.
ALTER TABLE providers
	ADD COLUMN models JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(models) = 'array');
ALTER TABLE provider_credentials
	ADD COLUMN price_rate TEXT NOT NULL DEFAULT '' CHECK (price_rate ~ '^([0-9]{1,4}(\.[0-9]{1,3})?)?$'),
	ADD COLUMN spend_cap JSONB CHECK (spend_cap IS NULL OR jsonb_typeof(spend_cap) = 'object');
-- The spend of a credential is summed by provider and credential label.
CREATE INDEX usage_logs_credential ON usage_logs (provider, credential, created_at) WHERE cost > 0;
