-- 000032_block_choices.sql — review decks: each panel carries its own choices.
--
-- `blocks.choices` holds the choices the human has on a panel:
--   NULL                           a block deposited before this migration: the deck's own
--                                  nature and choices still apply to it;
--   []                             a panel that asks no decision;
--   [{key, label, resume}, ...]    2 to 4 choices.
-- Historical rows are left as they are: nothing is rewritten.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE blocks ADD COLUMN IF NOT EXISTS choices JSONB;

ALTER TABLE blocks DROP CONSTRAINT IF EXISTS blocks_choices_check;
ALTER TABLE blocks ADD CONSTRAINT blocks_choices_check CHECK (
    choices IS NULL
    OR CASE jsonb_typeof(choices)
         WHEN 'array' THEN jsonb_array_length(choices) IN (0, 2, 3, 4)
         ELSE FALSE
       END
);
