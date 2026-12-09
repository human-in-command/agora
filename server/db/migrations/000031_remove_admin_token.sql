-- Remove the legacy administration token: the server no longer issues it nor grants it
-- any right. Revoke the tokens still active on an administration entry, and retire the
-- entry. Nothing is deleted: the rows stay for the record, and is_operator keeps the
-- entry from being enrolled as a machine.
-- Left in place: the interface entry, which may carry the flag, and an entry agents ran
-- on (only its token is revoked).
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

UPDATE machine_tokens t
SET revoked_at = now(), revoked_by = 'migration', revoked_reason = 'administration token removed'
FROM machines m
WHERE m.id = t.machine_id AND m.is_operator AND t.revoked_at IS NULL;

UPDATE machines m
SET retired_at = now()
WHERE m.is_operator AND NOT m.is_interface AND m.kind = 'machine' AND m.retired_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM agents a WHERE a.machine_id = m.id);
