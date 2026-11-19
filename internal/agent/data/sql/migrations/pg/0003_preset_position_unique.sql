-- One place per preset: concurrent creates that read the same MAX(position)
-- meet on this index and the later one takes the next place. Rows that
-- already share a place are renumbered in list order first.
UPDATE agent_presets SET position = r.n
FROM (SELECT owner, id, row_number() OVER (PARTITION BY owner ORDER BY position, name, id) - 1 AS n
	FROM agent_presets) AS r
WHERE agent_presets.owner = r.owner AND agent_presets.id = r.id AND agent_presets.position <> r.n;
CREATE UNIQUE INDEX agent_presets_position ON agent_presets (owner, position);
