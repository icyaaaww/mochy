CREATE INDEX activity_session_order ON activity_entries (owner, (substr((body::jsonb ->> 'last_activity_at'),1,19) || substr(replace(substr((body::jsonb ->> 'last_activity_at'),21),'Z','') || '000000000',1,9)) DESC, branch DESC);
CREATE INDEX activity_session_pins ON activity_entries (owner, tree) WHERE (body::jsonb ->> 'pinned') = 'true';
