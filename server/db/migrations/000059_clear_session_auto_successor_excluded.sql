-- The per-session "do not hand off automatically" exception is removed
-- (#1038): the flag is no longer read or written anywhere, so sessions that
-- carried it become ordinary sessions again. The column stays (additive
-- migrations never drop) and is reset to FALSE here.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

UPDATE sessions SET auto_successor_excluded = FALSE
    WHERE auto_successor_excluded;
