-- Capability names move from the `agora/` prefix to `odea/` (0.6.0): the keys of
-- the JSONB `capabilities` columns (machines, tool_accounts, installations,
-- sessions, at any depth: `present`, `missing`, `missing_codes`, per-machine
-- entries) and `actions.type`. Only the closed vocabulary of
-- shared/capabilities.yaml is renamed (`agora/session.*`, `agora/host.*`,
-- `agora/account.*`); the unprefixed historical names ('launch', 'spawn', ...)
-- are untouched. No row is deleted: a key or a value is renamed in place, the
-- history stays readable under the new name.
-- Only object KEYS are renamed: `present`, `missing`, `missing_codes` and
-- `missing_kinds` are objects keyed by capability name, and the strings found as
-- values (reasons, `gaps`, `stale`) are texts that no code compares to a name.
-- Additive migration: single-transaction safe, idempotent (a row is rewritten
-- only while an old key is still there), no CONCURRENTLY.
--
-- Manual way back (there is no automatic "down"), also one transaction:
--
--   BEGIN;
--   CREATE OR REPLACE FUNCTION pg_temp.swap_capability_keys(j jsonb) RETURNS jsonb
--   LANGUAGE plpgsql IMMUTABLE AS $f$ ... the body below, with
--     '^odea/(session|host|account)\.' as the matching pattern, 'odea/' as the
--     old prefix and 'agora/' as the new one ... $f$;
--   UPDATE machines SET capabilities = pg_temp.swap_capability_keys(capabilities)
--    WHERE capabilities::text ~ '"odea/(session|host|account)\.';
--   (same UPDATE for tool_accounts, installations, sessions)
--   UPDATE actions SET type = 'agora/' || substr(type, 6) WHERE type LIKE 'odea/%';
--   DELETE FROM schema_migrations WHERE version = '000064_capabilities_odea_prefix.sql';
--   COMMIT;
--
-- Run it only with the previous server version stopped: that version reads the
-- `agora/` names.

CREATE OR REPLACE FUNCTION pg_temp.swap_capability_keys(j jsonb) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE AS $f$
BEGIN
    CASE jsonb_typeof(j)
    WHEN 'object' THEN
        -- Renamed keys are aggregated first: if an object already holds the new
        -- name next to the old one, the new one wins.
        RETURN COALESCE((
            SELECT jsonb_object_agg(
                       CASE WHEN e.key ~ '^agora/(session|host|account)\.'
                            THEN 'odea/' || substr(e.key, 7)
                            ELSE e.key END,
                       pg_temp.swap_capability_keys(e.value)
                       ORDER BY (e.key ~ '^agora/(session|host|account)\.') DESC)
              FROM jsonb_each(j) AS e), '{}'::jsonb);
    WHEN 'array' THEN
        RETURN COALESCE((
            SELECT jsonb_agg(pg_temp.swap_capability_keys(a.value) ORDER BY a.ord)
              FROM jsonb_array_elements(j) WITH ORDINALITY AS a(value, ord)), '[]'::jsonb);
    ELSE
        RETURN j;
    END CASE;
END
$f$;

UPDATE machines
   SET capabilities = pg_temp.swap_capability_keys(capabilities)
 WHERE capabilities::text ~ '"agora/(session|host|account)\.';

UPDATE tool_accounts
   SET capabilities = pg_temp.swap_capability_keys(capabilities)
 WHERE capabilities::text ~ '"agora/(session|host|account)\.';

UPDATE installations
   SET capabilities = pg_temp.swap_capability_keys(capabilities)
 WHERE capabilities::text ~ '"agora/(session|host|account)\.';

UPDATE sessions
   SET capabilities = pg_temp.swap_capability_keys(capabilities)
 WHERE capabilities::text ~ '"agora/(session|host|account)\.';

UPDATE actions
   SET type = 'odea/' || substr(type, 7)
 WHERE type ~ '^agora/(session|host|account)\.';

DROP FUNCTION IF EXISTS pg_temp.swap_capability_keys(jsonb);
