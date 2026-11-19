-- The Pending log had no producer outside execution: input that arrives
-- while a branch has a writer goes to the inbox, and admission writes the
-- first message into history (M59 step 4, D-r4-5). Its tables are empty.
DROP TABLE execution_pending_heads;
DROP TABLE execution_pending;
