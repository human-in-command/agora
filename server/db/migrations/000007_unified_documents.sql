-- Unified documents: files carried by messages, document lifecycle
-- (draft / ready / reviewed), review rounds, one canonical choice format,
-- remark replies, full-text search on blocks. Additive only: originals are
-- kept (carrier messages stay, legacy choice JSON is copied aside).

-- 1. Files carried by a message. Replaces the one-carrier-message-per-file
--    model; a message may carry several files.
CREATE TABLE IF NOT EXISTS message_files (
    message_id    BIGINT  NOT NULL REFERENCES messages(id),
    attachment_id BIGINT  NOT NULL REFERENCES attachments(id),
    position      INTEGER NOT NULL CHECK (position >= 1),
    PRIMARY KEY (message_id, attachment_id),
    UNIQUE (message_id, position)
);
CREATE INDEX IF NOT EXISTS ix_message_files_attachment ON message_files (attachment_id);

INSERT INTO message_files (message_id, attachment_id, position)
SELECT a.message_id, a.id, 1
FROM attachments a
WHERE a.message_id IS NOT NULL
ON CONFLICT DO NOTHING;

-- 2. Carrier messages ("1 attachment: x.png (…)" / "1 pièce jointe : …"):
--    kept, flagged so readers and the UI can hide them. A carrier that also
--    holds real text (several lines) stays a normal message.
ALTER TABLE messages ADD COLUMN IF NOT EXISTS carrier BOOLEAN NOT NULL DEFAULT false;

UPDATE messages m
SET carrier = true
FROM attachments a
WHERE a.message_id = m.id
  AND (
    btrim(m.content) = ''
    OR (m.content ~ '^[0-9]+ (attachments?|pièces? jointes?) ?: '
        AND position(E'\n' IN btrim(m.content)) = 0)
  );

-- 3. Document lifecycle and rounds. Default 'ready' keeps old clients
--    (deck open, deposit) behaving as today: visible at once.
ALTER TABLE decks
    ADD COLUMN IF NOT EXISTS state         TEXT    NOT NULL DEFAULT 'ready',
    ADD COLUMN IF NOT EXISTS round         INTEGER NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS ready_at      TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS ready_by      BIGINT REFERENCES agents(id),
    ADD COLUMN IF NOT EXISTS ready_session BIGINT REFERENCES sessions(id),
    ADD COLUMN IF NOT EXISTS reviewed_at   TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS choice_legacy JSONB;

ALTER TABLE decks DROP CONSTRAINT IF EXISTS decks_state_check;
ALTER TABLE decks ADD CONSTRAINT decks_state_check
    CHECK (state IN ('draft', 'ready', 'reviewed'));
ALTER TABLE decks DROP CONSTRAINT IF EXISTS decks_round_check;
ALTER TABLE decks ADD CONSTRAINT decks_round_check CHECK (round >= 1);

UPDATE decks
SET ready_at = created_at, ready_by = owner_agent, ready_session = created_session
WHERE ready_at IS NULL;

-- A document the human already filed (read, decided, or dismissed unopened)
-- is reviewed.
UPDATE decks d
SET state = 'reviewed', reviewed_at = r.filed_at
FROM (
    SELECT deck_id, max(filed_at) AS filed_at
    FROM deck_reads
    WHERE filed_at IS NOT NULL
    GROUP BY deck_id
) r
WHERE r.deck_id = d.id
  AND d.audience = 'human';

CREATE INDEX IF NOT EXISTS ix_decks_thread_state ON decks (thread_id, state) WHERE archived_at IS NULL;

ALTER TABLE blocks         ADD COLUMN IF NOT EXISTS round INTEGER NOT NULL DEFAULT 1;
ALTER TABLE block_versions ADD COLUMN IF NOT EXISTS round INTEGER NOT NULL DEFAULT 1;
ALTER TABLE block_remarks  ADD COLUMN IF NOT EXISTS round INTEGER NOT NULL DEFAULT 1;
CREATE INDEX IF NOT EXISTS ix_blocks_deck_round ON blocks (deck_id, round, position);

-- 4. Replies between remarks (the CLI already sends --reply-to; the Go
--    server had nowhere to store it).
ALTER TABLE block_remarks ADD COLUMN IF NOT EXISTS reply_to BIGINT REFERENCES block_remarks(id);

-- 5. One canonical choice format: [{"key","label","resume"}], legacy French
--    keys normalised exactly like domain.NormalizeDeckChoiceKey. The original
--    JSON is kept in choice_legacy.
UPDATE decks d
SET choice_legacy = d.choice,
    choice = (
        SELECT jsonb_agg(
                   jsonb_build_object(
                       'key', CASE coalesce(e->>'key', e->>'cle')
                                  WHEN 'retenu'    THEN 'kept'
                                  WHEN 'a_refaire' THEN 'to_redo'
                                  WHEN 'ecarte'    THEN 'discarded'
                                  WHEN 'a_voir'    THEN 'to_review'
                                  ELSE coalesce(e->>'key', e->>'cle')
                              END,
                       'label',  coalesce(e->>'label', e->>'libelle'),
                       'resume', coalesce((e->>'resume')::boolean, (e->>'reprise')::boolean, false)
                   )
                   ORDER BY t.ord)
        FROM jsonb_array_elements(d.choice) WITH ORDINALITY AS t(e, ord)
    )
WHERE d.choice IS NOT NULL
  AND d.choice_legacy IS NULL;

-- 2..5 entries: two existing decks have 5 choices and stay valid. The
-- application refuses more than 4 on new writes. "resume" may be omitted
-- (Go marshals it with omitempty).
ALTER TABLE decks DROP CONSTRAINT IF EXISTS decks_choice_check;
ALTER TABLE decks ADD CONSTRAINT decks_choice_check CHECK (
    choice IS NULL OR (
        jsonb_typeof(choice) = 'array'
        AND jsonb_array_length(choice) BETWEEN 2 AND 5
        AND NOT jsonb_path_exists(choice,
            '$[*] ? (!exists(@.key) || !exists(@.label) || exists(@.cle) || exists(@.libelle) || exists(@.reprise))')
    )
);

-- 6. Full-text search on blocks (documents.search_vector reads the stale copy
--    in documents.content: 119 documents edited since are searched on their
--    first version).
ALTER TABLE blocks ADD COLUMN IF NOT EXISTS search_vector tsvector
    GENERATED ALWAYS AS (
        to_tsvector('agora_search'::regconfig, coalesce(content, '') || ' ' || coalesce(caption, ''))
    ) STORED;
CREATE INDEX IF NOT EXISTS ix_blocks_search_vector ON blocks USING gin (search_vector);
