-- Let the human suspend a tool account (#121): a 'suspended' choice next to 'manual_only'.
-- A confirmed 'suspended' row takes the account out of play entirely (arbitration and
-- explicit --tool / --model); 'excluded' resumes it. Running sessions are not touched.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE tool_account_choices
    DROP CONSTRAINT IF EXISTS tool_account_choices_kind_check;

ALTER TABLE tool_account_choices
    ADD CONSTRAINT tool_account_choices_kind_check CHECK (kind IN ('manual_only', 'suspended'));
