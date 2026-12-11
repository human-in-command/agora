-- A machine's agents launch sessions on that machine; `launches_elsewhere` says that they
-- may also launch them on their owner's other machines. The owner decides it in the
-- interface.
-- It is set once, when the column appears, on each owner's oldest active machine, and
-- never again by a migration: the owner decides afterwards.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'machines'
          AND column_name = 'launches_elsewhere'
    ) THEN
        ALTER TABLE machines
            ADD COLUMN launches_elsewhere BOOLEAN NOT NULL DEFAULT FALSE;
        UPDATE machines m
        SET launches_elsewhere = TRUE
        WHERE m.kind = 'machine'
          AND NOT m.is_operator
          AND NOT m.is_interface
          AND m.retired_at IS NULL
          AND NOT EXISTS (
              SELECT 1
              FROM machines o
              WHERE o.owner_user_id = m.owner_user_id
                AND o.kind = 'machine'
                AND NOT o.is_operator
                AND NOT o.is_interface
                AND o.retired_at IS NULL
                AND (o.created_at, o.id) < (m.created_at, m.id)
          );
    END IF;
END
$$;
