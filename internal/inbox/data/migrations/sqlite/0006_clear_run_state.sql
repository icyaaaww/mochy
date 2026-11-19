-- A run is its root execution now (M59 step 4, D-r4-23): pending items and
-- every question refer to runs that no longer exist. Destructive by
-- decision; delivered items stay as history.
DELETE FROM inbox_items WHERE state = 'pending';
DELETE FROM inbox_questions;
