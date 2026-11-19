-- A question's conclusion is the result slot of its question execution
-- (M59 step 4, D-r4-6): the row keeps only what was asked. 0006 already
-- cleared every question, so nothing is lost (D-r4-23).
DROP INDEX inbox_questions_pending;
DROP INDEX inbox_questions_ended;
ALTER TABLE inbox_questions DROP COLUMN outcome_kind;
ALTER TABLE inbox_questions DROP COLUMN outcome;
ALTER TABLE inbox_questions DROP COLUMN ended_at;
