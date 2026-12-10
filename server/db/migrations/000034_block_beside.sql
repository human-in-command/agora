-- 000034_block_beside.sql — review decks: the agent places each panel.
--
-- `blocks.beside` says where a panel goes:
--   NULL    a block deposited before this migration: the interface still arranges
--           the images of its deck by itself, at the size the human picked;
--   FALSE   below the panel before it;
--   TRUE    beside the panel before it.
-- Historical rows are left as they are: nothing is rewritten.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE blocks ADD COLUMN IF NOT EXISTS beside BOOLEAN;
