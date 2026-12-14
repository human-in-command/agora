-- Relabel past sessions (and their linked spawn actions) whose recorded
-- tool_account_id disagrees with the model they actually ran, touching only
-- unambiguous cases:
--   1. Exact (case-insensitive) model match in installation_accounts.models
--      on the session's installation where exactly one account declares it.
--   2. Explicit "<provider>/..." prefix (excluding "account:*") matching a
--      single tool_account of that provider on the installation, or (when the
--      model/binding is historical) a single tool_account of that provider
--      owned by the same user.
-- Human sessions, sessions without a concrete model ('auto', 'default', blank
-- or NULL), and ambiguous cases (2+ matching accounts) are left untouched.
-- Additive migration: single-transaction safe, idempotent, no CONCURRENTLY.

WITH session_context AS (
    SELECT s.id AS session_id,
           s.spawn_action_id,
           s.tool_account_id AS current_account_id,
           m.owner_user_id,
           COALESCE(
               s.installation_id,
               sa.target_installation_id,
               (SELECT i.id
                FROM installations i
                WHERE i.machine_id = a.machine_id
                  AND lower(btrim(i.tool)) = CASE lower(btrim(COALESCE(
                          NULLIF(btrim(sa.parameters->>'tool'), ''),
                          NULLIF(btrim(s.adapter), ''),
                          a.agent_type,
                          ''
                      )))
                      WHEN 'claude'       THEN 'claude-code'
                      WHEN 'claude_code'  THEN 'claude-code'
                      WHEN 'claudecode'   THEN 'claude-code'
                      WHEN 'gemini-cli'   THEN 'gemini'
                      WHEN 'gemini_cli'   THEN 'gemini'
                      WHEN 'cursor'       THEN 'cursor-agent'
                      WHEN 'cursor_agent' THEN 'cursor-agent'
                      WHEN 'codex-cli'    THEN 'codex'
                      WHEN 'codex_cli'    THEN 'codex'
                      WHEN 'open-code'    THEN 'opencode'
                      WHEN 'open_code'    THEN 'opencode'
                      ELSE lower(btrim(COALESCE(
                          NULLIF(btrim(sa.parameters->>'tool'), ''),
                          NULLIF(btrim(s.adapter), ''),
                          a.agent_type,
                          ''
                      )))
                  END
                ORDER BY i.id ASC
                LIMIT 1)
           ) AS resolved_installation_id,
           lower(btrim(COALESCE(
               NULLIF(btrim(s.model), ''),
               NULLIF(btrim(sa.parameters->>'model'), ''),
               ''
           ))) AS eff_model
    FROM sessions s
    JOIN agents a ON a.id = s.agent_id
    JOIN machines m ON m.id = a.machine_id
    LEFT JOIN actions sa ON sa.id = s.spawn_action_id
    WHERE lower(btrim(COALESCE(a.agent_type, ''))) NOT IN ('human', 'humain')
),
concrete_sessions AS (
    SELECT session_id,
           spawn_action_id,
           current_account_id,
           owner_user_id,
           resolved_installation_id,
           eff_model,
           CASE
               WHEN position('/' IN eff_model) > 1
                AND split_part(eff_model, '/', 1) NOT LIKE 'account:%'
               THEN split_part(eff_model, '/', 1)
               ELSE ''
           END AS model_prefix
    FROM session_context
    WHERE eff_model <> ''
      AND eff_model NOT IN ('auto', 'default')
),
ia_models AS (
    SELECT ia.installation_id,
           ia.tool_account_id,
           lower(btrim(
               CASE jsonb_typeof(elem)
                   WHEN 'string' THEN elem #>> '{}'
                   WHEN 'object' THEN COALESCE(elem->>'id', '')
                   ELSE ''
               END
           )) AS model_id
    FROM installation_accounts ia
    CROSS JOIN LATERAL jsonb_array_elements(
        CASE WHEN ia.models IS NOT NULL AND jsonb_typeof(ia.models) = 'array'
             THEN ia.models
             ELSE '[]'::jsonb
        END
    ) AS elem
),
direct_match AS (
    SELECT cs.session_id,
           CASE WHEN COUNT(DISTINCT im.tool_account_id) = 1
                THEN MIN(im.tool_account_id)
           END AS account_id,
           COUNT(DISTINCT im.tool_account_id) AS match_count
    FROM concrete_sessions cs
    JOIN ia_models im
      ON im.installation_id = cs.resolved_installation_id
     AND im.model_id = cs.eff_model
    WHERE cs.resolved_installation_id IS NOT NULL
    GROUP BY cs.session_id
),
inst_prefix_match AS (
    SELECT cs.session_id,
           CASE WHEN COUNT(DISTINCT ia.tool_account_id) = 1
                THEN MIN(ia.tool_account_id)
           END AS account_id,
           COUNT(DISTINCT ia.tool_account_id) AS match_count
    FROM concrete_sessions cs
    JOIN installation_accounts ia ON ia.installation_id = cs.resolved_installation_id
    JOIN tool_accounts ta ON ta.id = ia.tool_account_id
    WHERE cs.resolved_installation_id IS NOT NULL
      AND cs.model_prefix <> ''
      AND lower(btrim(ta.provider)) = cs.model_prefix
    GROUP BY cs.session_id
),
owner_prefix_match AS (
    SELECT cs.session_id,
           CASE WHEN COUNT(DISTINCT ta.id) = 1
                THEN MIN(ta.id)
           END AS account_id,
           COUNT(DISTINCT ta.id) AS match_count
    FROM concrete_sessions cs
    JOIN tool_accounts ta
      ON ta.owner_user_id = cs.owner_user_id
     AND lower(btrim(ta.provider)) = cs.model_prefix
    WHERE cs.model_prefix <> ''
    GROUP BY cs.session_id
),
resolved_sessions AS (
    SELECT cs.session_id,
           cs.spawn_action_id,
           CASE
               WHEN dm.match_count > 1 THEN NULL
               WHEN dm.match_count = 1 THEN dm.account_id
               WHEN ipm.match_count > 1 THEN NULL
               WHEN ipm.match_count = 1 THEN ipm.account_id
               WHEN opm.match_count = 1 THEN opm.account_id
               ELSE NULL
           END AS target_account_id
    FROM concrete_sessions cs
    LEFT JOIN direct_match dm ON dm.session_id = cs.session_id
    LEFT JOIN inst_prefix_match ipm ON ipm.session_id = cs.session_id
    LEFT JOIN owner_prefix_match opm ON opm.session_id = cs.session_id
),
updated_sessions AS (
    UPDATE sessions s
    SET tool_account_id = rs.target_account_id
    FROM resolved_sessions rs
    WHERE s.id = rs.session_id
      AND rs.target_account_id IS NOT NULL
      AND s.tool_account_id IS DISTINCT FROM rs.target_account_id
    RETURNING rs.spawn_action_id, rs.target_account_id
)
UPDATE actions a
SET target_tool_account_id = us.target_account_id
FROM updated_sessions us
WHERE a.id = us.spawn_action_id
  AND us.spawn_action_id IS NOT NULL
  AND a.target_tool_account_id IS DISTINCT FROM us.target_account_id;
