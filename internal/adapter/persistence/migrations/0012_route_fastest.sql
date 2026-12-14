-- The fastest strategy.
ALTER TABLE routes DROP CONSTRAINT routes_strategy_check;
ALTER TABLE routes ADD CONSTRAINT routes_strategy_check CHECK (strategy IN ('priority', 'weighted', 'fastest'));
