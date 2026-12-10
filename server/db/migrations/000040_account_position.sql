-- When Agora takes a subscription on its own (#258): 'first', 'after' (once the first ones
-- are exhausted) or 'named' (only when its tool or model is named). It replaces the
-- 'manual_only' choice and the fixed list of backup providers, which both start as 'named'
-- so nothing opens by itself. An owner whose every account is a backup provider keeps them
-- 'first', unless they reserved them. Positions are set when the column appears, and never
-- again. The old 'manual_only' rows stay, unread.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'tool_accounts'
          AND column_name = 'position'
    ) THEN
        ALTER TABLE tool_accounts
            ADD COLUMN position TEXT NOT NULL DEFAULT 'first'
            CONSTRAINT tool_accounts_position_check CHECK (position IN ('first', 'after', 'named'));
        UPDATE tool_accounts ta
        SET position = 'named'
        WHERE EXISTS (
                  SELECT 1
                  FROM tool_accounts same
                  JOIN tool_account_choices c ON c.tool_account_id = same.id
                  WHERE same.owner_user_id = ta.owner_user_id
                    AND lower(same.provider) = lower(ta.provider)
                    AND c.kind = 'manual_only' AND c.state = 'confirmed'
              )
           OR (lower(ta.provider) IN ('cursor', 'openrouter', 'mistral', 'openai')
               AND EXISTS (
                  SELECT 1
                  FROM tool_accounts other
                  WHERE other.owner_user_id = ta.owner_user_id
                    AND lower(other.provider) NOT IN ('cursor', 'openrouter', 'mistral', 'openai')
              ));
    END IF;
END
$$;
