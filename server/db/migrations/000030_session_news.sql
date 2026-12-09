-- Announcements for agents (#44): the last announcement a session received
-- (domain.AgentNews IDs). Sessions already open start at 0 and receive them all;
-- a new session is created at the latest one, its welcome sheet being current.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

ALTER TABLE sessions ADD COLUMN IF NOT EXISTS news_through INTEGER NOT NULL DEFAULT 0;
