-- Canonical Windows repository keys (domain.RepoPathKey): lowercase, `\`
-- separators, no trailing separator. Rows written before the server compared
-- Windows paths without case (`C:/Users/x`, `c:\Users\x\`) are folded onto the
-- canonical key so that one folder is one decision.
-- Additive migration: single-transaction safe, idempotent (a second run finds
-- nothing to fold), no concurrent index builds.
-- Scope: inventory_choices of kind repository / repository_zdr, and
-- ignored_repositories path keys. root / trusted_root keep their stored spelling:
-- deployed connectors look them up by their own spelling; the server compares
-- them through RepoPathKey when reading.
-- Conflicts on UNIQUE (machine_id, kind, key): the latest decision is kept (the
-- one an upsert would have left); POSIX keys and bare folder names are untouched.

WITH cand AS (
    SELECT id, machine_id, kind, decided_at,
           regexp_replace(lower(replace(key, '/', '\')), '\\+$', '') AS canon
    FROM inventory_choices
    WHERE kind IN ('repository', 'repository_zdr')
      AND (key ~ '^[A-Za-z]:' OR strpos(key, '\') > 0)
), ranked AS (
    SELECT id, row_number() OVER (
               PARTITION BY machine_id, kind, canon
               ORDER BY decided_at DESC, id DESC) AS rn
    FROM cand
    WHERE length(canon) > 3
)
DELETE FROM inventory_choices ic
USING ranked r
WHERE ic.id = r.id AND r.rn > 1;

UPDATE inventory_choices ic
SET key = c.canon
FROM (
    SELECT id, regexp_replace(lower(replace(key, '/', '\')), '\\+$', '') AS canon
    FROM inventory_choices
    WHERE kind IN ('repository', 'repository_zdr')
      AND (key ~ '^[A-Za-z]:' OR strpos(key, '\') > 0)
) c
WHERE ic.id = c.id AND length(c.canon) > 3 AND ic.key <> c.canon;

WITH cand AS (
    SELECT machine_id, key, ignored_at,
           regexp_replace(lower(replace(key, '/', '\')), '\\+$', '') AS canon
    FROM ignored_repositories
    WHERE key ~ '^[A-Za-z]:' OR strpos(key, '\') > 0
), ranked AS (
    SELECT machine_id, key, row_number() OVER (
               PARTITION BY machine_id, canon
               ORDER BY ignored_at DESC, (key = canon) DESC, key) AS rn
    FROM cand
    WHERE length(canon) > 3
)
DELETE FROM ignored_repositories ig
USING ranked r
WHERE ig.machine_id = r.machine_id AND ig.key = r.key AND r.rn > 1;

UPDATE ignored_repositories ig
SET key = regexp_replace(lower(replace(ig.key, '/', '\')), '\\+$', '')
WHERE (ig.key ~ '^[A-Za-z]:' OR strpos(ig.key, '\') > 0)
  AND length(regexp_replace(lower(replace(ig.key, '/', '\')), '\\+$', '')) > 3
  AND ig.key <> regexp_replace(lower(replace(ig.key, '/', '\')), '\\+$', '');
