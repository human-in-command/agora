-- Separate threadless session warning timestamp from repository end-prompt timestamp.
ALTER TABLE sessions
    ADD COLUMN IF NOT EXISTS without_thread_warned_at TIMESTAMPTZ;

-- Allow machine-targeted spawn actions (such as handoff launches before an
-- installation row is recorded) to omit target_session_id when parameters
-- carry machine_id.
ALTER TABLE actions
    DROP CONSTRAINT IF EXISTS actions_check;
ALTER TABLE actions
    ADD CONSTRAINT actions_check CHECK (
        target_session_id IS NOT NULL
        OR target_installation_id IS NOT NULL
        OR target_tool_account_id IS NOT NULL
        OR (parameters IS NOT NULL AND parameters ? 'machine_id')
    );
