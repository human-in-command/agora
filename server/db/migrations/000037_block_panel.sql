-- 000037_block_panel.sql — review decks: a panel holds several contents.
--
-- `blocks.panel_id` files a block in the panel that another block opens:
--   NULL      the block is a panel of its own, or opens one;
--   not NULL  a content of the panel that this other block opens, which carries the
--             choices, the verdict and the place of the whole panel.
-- Historical rows are left as they are: each remains a panel of its own.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE blocks ADD COLUMN IF NOT EXISTS panel_id BIGINT REFERENCES blocks (id);

CREATE INDEX IF NOT EXISTS blocks_panel_idx ON blocks (panel_id) WHERE panel_id IS NOT NULL;
