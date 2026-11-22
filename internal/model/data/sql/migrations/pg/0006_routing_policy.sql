ALTER TABLE model_settings ADD COLUMN routing_policy text NOT NULL DEFAULT '';
ALTER TABLE model_channels ADD COLUMN routing_policy text NOT NULL DEFAULT '';
