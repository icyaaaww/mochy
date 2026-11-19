-- A question is a child execution of kind question (M59 step 4, D-r4-6);
-- a starting process restarts the away clock of the live ones, which this
-- index finds without reading every execution ever kept.
CREATE INDEX execution_executions_live_questions ON execution_executions (id)
	WHERE kind = 'question' AND state IN ('live', 'stopping');
