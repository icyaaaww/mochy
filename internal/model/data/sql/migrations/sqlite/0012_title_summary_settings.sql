ALTER TABLE model_settings ADD COLUMN title_summary_enabled integer NOT NULL DEFAULT 1;
ALTER TABLE model_settings ADD COLUMN title_summary_model text NOT NULL DEFAULT '';
