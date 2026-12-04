package postgres_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

// pre000007MigrationsFS returns an in-memory FS containing only migrations
// strictly before 000007_unified_documents.sql so tests can seed legacy rows
// and then run the real 000007 migration.
func pre000007MigrationsFS(t *testing.T) fs.FS {
	t.Helper()
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}
	mem := fstest.MapFS{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		if e.Name() >= "000007_" {
			continue
		}
		data, err := fs.ReadFile(migrations.FS, e.Name())
		if err != nil {
			t.Fatalf("read migration %s: %v", e.Name(), err)
		}
		mem[e.Name()] = &fstest.MapFile{Data: data}
	}
	return mem
}

func TestUnifiedDocumentsMigration000007(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Apply schema up to 000006 only.
	if err := postgres.MigrateFromFS(ctx, pool, pre000007MigrationsFS(t)); err != nil {
		t.Fatalf("migrate pre-000007: %v", err)
	}

	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	filedAt := now.Add(30 * time.Minute)

	// Seed baseline actor, session, and thread.
	var userID, machineID, agentID, humanAgentID, sessionID, threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('operator', 'Operator', 'operator@example.test', TRUE, $1) RETURNING id
	`, now).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'devbox', 'machine', TRUE, FALSE, $2) RETURNING id
	`, userID, now).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'ai', 'worker', 'agora', NULL, $2, $2) RETURNING id
	`, machineID, now).Scan(&agentID); err != nil {
		t.Fatalf("seed ai agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', 'operator', 'agora', $2, $3, $3) RETURNING id
	`, machineID, userID, now).Scan(&humanAgentID); err != nil {
		t.Fatalf("seed human agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 's0001', 'cli', 'poll', $2, $2) RETURNING id
	`, agentID, now).Scan(&sessionID); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, owner_user_id, created_by, created_session, state, scope, created_at, last_activity_at)
		VALUES ('Migration Verification', $1, $2, $3, 'open', 'personal', $4, $4) RETURNING id
	`, userID, agentID, sessionID, now).Scan(&threadID); err != nil {
		t.Fatalf("seed thread: %v", err)
	}

	// Seed messages and attachments covering carrier and non-carrier cases.
	seedMsg := func(content string) int64 {
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content, created_at)
			VALUES ($1, $2, 'message', $3, $4, $5, $6) RETURNING id
		`, threadID, userID, agentID, sessionID, content, now).Scan(&id); err != nil {
			t.Fatalf("seed message %q: %v", content, err)
		}
		return id
	}
	seedAtt := func(msgID *int64, name string) int64 {
		var id int64
		if err := pool.QueryRow(ctx, `
			INSERT INTO attachments (thread_id, message_id, name, content_type, size_bytes, sha256, object_key, created_by, created_session, created_at)
			VALUES ($1, $2, $3, 'image/png', 1024, repeat('a', 64), 'obj/' || $3, $4, $5, $6) RETURNING id
		`, threadID, msgID, name, agentID, sessionID, now).Scan(&id); err != nil {
			t.Fatalf("seed attachment %q: %v", name, err)
		}
		return id
	}

	msgCarrierFR := seedMsg("1 pièce jointe : diagram.png (1024 B)")
	msgCarrierEN := seedMsg("1 attachment: spec.png (1024 B)")
	msgCarrierEmpty := seedMsg("   ")
	msgMultilineWithAtt := seedMsg("1 attachment: notes.png (1024 B)\nDetailed explanation on line two.")
	msgPlain := seedMsg("Plain message with no attachment.")

	attFR := seedAtt(&msgCarrierFR, "diagram.png")
	attEN := seedAtt(&msgCarrierEN, "spec.png")
	attEmpty := seedAtt(&msgCarrierEmpty, "blank.png")
	attMulti := seedAtt(&msgMultilineWithAtt, "notes.png")
	_ = seedAtt(nil, "unlinked.png")

	// Seed decks with legacy French choices, mixed choices, agents audience, and 5 choices.
	legacyFrenchChoices := `[{"cle":"retenu","libelle":"Retenu","reprise":false},{"cle":"a_refaire","libelle":"À refaire","reprise":true},{"cle":"ecarte","libelle":"Écarté","reprise":false}]`
	mixedChoices := `[{"key":"a_voir","label":"Review","resume":false},{"cle":"valide","libelle":"Validé","reprise":false},{"key":"rework","label":"Rework","reprise":true}]`
	fiveChoices := `[{"key":"c1","label":"One"},{"key":"c2","label":"Two"},{"key":"c3","label":"Three"},{"key":"c4","label":"Four"},{"key":"c5","label":"Five","resume":true}]`

	var deckReviewedID, deckMixedID, deckAgentsID, deckFiveID, docDeckID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, owner_agent, created_session, created_at, nature, choice, audience)
		VALUES ($1, 'Reviewed Legacy Deck', $2, $3, $4, 'decide', $5::jsonb, 'human') RETURNING id
	`, threadID, agentID, sessionID, now, legacyFrenchChoices).Scan(&deckReviewedID); err != nil {
		t.Fatalf("seed deckReviewed: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO deck_reads (user_id, deck_id, seen_at, opened_at, filed_at, filed_comment)
		VALUES ($1, $2, $3, $3, $4, 'decided')
	`, userID, deckReviewedID, now, filedAt); err != nil {
		t.Fatalf("seed deck_reads reviewed: %v", err)
	}

	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, owner_agent, created_session, created_at, nature, choice, audience)
		VALUES ($1, 'Mixed Choices Deck', $2, $3, $4, 'decide', $5::jsonb, 'human') RETURNING id
	`, threadID, agentID, sessionID, now, mixedChoices).Scan(&deckMixedID); err != nil {
		t.Fatalf("seed deckMixed: %v", err)
	}

	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, owner_agent, created_session, created_at, nature, choice, audience)
		VALUES ($1, 'Agents Deck', $2, $3, $4, 'read', NULL, 'agents') RETURNING id
	`, threadID, agentID, sessionID, now).Scan(&deckAgentsID); err != nil {
		t.Fatalf("seed deckAgents: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO deck_reads (user_id, deck_id, seen_at, opened_at, filed_at, filed_comment)
		VALUES ($1, $2, $3, $3, $4, 'read')
	`, userID, deckAgentsID, now, filedAt); err != nil {
		t.Fatalf("seed deck_reads agents: %v", err)
	}

	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, owner_agent, created_session, created_at, nature, choice, audience)
		VALUES ($1, 'Five Choice Deck', $2, $3, $4, 'decide', $5::jsonb, 'human') RETURNING id
	`, threadID, agentID, sessionID, now, fiveChoices).Scan(&deckFiveID); err != nil {
		t.Fatalf("seed deckFive: %v", err)
	}

	// Seed a document whose documents.content is stale compared to blocks.content.
	if err := pool.QueryRow(ctx, `
		INSERT INTO decks (thread_id, title, owner_agent, created_session, created_at, nature, audience)
		VALUES ($1, 'Backing Doc', $2, $3, $4, 'read', 'human') RETURNING id
	`, threadID, agentID, sessionID, now).Scan(&docDeckID); err != nil {
		t.Fatalf("seed docDeck: %v", err)
	}
	var docBlockID, attBlockID, docID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO blocks (deck_id, thread_id, position, type, content, version, created_by, created_session, created_at, owner_agent, updated_by, updated_session, updated_at)
		VALUES ($1, $2, 1, 'text', 'Fresh block markdown with unique_fts_token', 2, $3, $4, $5, $3, $3, $4, $5) RETURNING id
	`, docDeckID, threadID, agentID, sessionID, now).Scan(&docBlockID); err != nil {
		t.Fatalf("seed docBlock: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO blocks (deck_id, thread_id, position, type, attachment_id, caption, status, version, created_by, created_session, created_at, owner_agent, updated_by, updated_session, updated_at)
		VALUES ($1, $2, 1, 'attachment', $3, 'Caption with unique_caption_token', 'kept', 1, $4, $5, $6, $4, $4, $5, $6) RETURNING id
	`, deckReviewedID, threadID, attFR, agentID, sessionID, now).Scan(&attBlockID); err != nil {
		t.Fatalf("seed attBlock: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO block_versions (block_id, version, operation, content, position, archived, by_agent, by_session, at)
		VALUES ($1, 1, 'add', 'Initial text', 1, FALSE, $2, $3, $4)
	`, docBlockID, agentID, sessionID, now); err != nil {
		t.Fatalf("seed block_version: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO documents (thread_id, deck_id, title, content, created_by, created_session, created_at)
		VALUES ($1, $2, 'Backing Doc', 'Stale documents.content copy', $3, $4, $5) RETURNING id
	`, threadID, docDeckID, agentID, sessionID, now).Scan(&docID); err != nil {
		t.Fatalf("seed document: %v", err)
	}

	var md5Before string
	if err := pool.QueryRow(ctx, `SELECT md5(string_agg(coalesce(content, ''), '' ORDER BY id)) FROM blocks`).Scan(&md5Before); err != nil {
		t.Fatalf("compute blocks md5 before: %v", err)
	}

	// Apply 000007_unified_documents.sql via the real migration runner.
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("postgres.Migrate (applying 000007): %v", err)
	}
	// Verify idempotency.
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("postgres.Migrate (idempotent rerun): %v", err)
	}

	// 1. Verify message_files backfill.
	var filesOK bool
	var msgFilesCount int
	if err := pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM message_files) = (SELECT count(*) FROM attachments WHERE message_id IS NOT NULL),
		       (SELECT count(*) FROM message_files)
	`).Scan(&filesOK, &msgFilesCount); err != nil {
		t.Fatalf("check message_files: %v", err)
	}
	if !filesOK || msgFilesCount != 4 {
		t.Fatalf("message_files backfill mismatch: filesOK=%v count=%d, want true / 4", filesOK, msgFilesCount)
	}
	for _, attID := range []int64{attFR, attEN, attEmpty, attMulti} {
		var pos int
		if err := pool.QueryRow(ctx, `SELECT position FROM message_files WHERE attachment_id = $1`, attID).Scan(&pos); err != nil || pos != 1 {
			t.Fatalf("message_files row for attachment %d: pos=%d err=%v, want 1", attID, pos, err)
		}
	}

	// 2. Verify carrier flags.
	checkCarrier := func(msgID int64, want bool, label string) {
		t.Helper()
		var got bool
		if err := pool.QueryRow(ctx, `SELECT carrier FROM messages WHERE id = $1`, msgID).Scan(&got); err != nil {
			t.Fatalf("query carrier for %s: %v", label, err)
		}
		if got != want {
			t.Fatalf("carrier(%s) = %v, want %v", label, got, want)
		}
	}
	checkCarrier(msgCarrierFR, true, "French single-line carrier")
	checkCarrier(msgCarrierEN, true, "English single-line carrier")
	checkCarrier(msgCarrierEmpty, true, "empty carrier")
	checkCarrier(msgMultilineWithAtt, false, "multiline message with attachment")
	checkCarrier(msgPlain, false, "plain message without attachment")

	// 3. Verify deck lifecycle states, ready_*, reviewed_at, and choice normalization.
	repo := postgres.NewContentRepo(pool)

	dkRev, err := repo.GetDeck(ctx, threadID, deckReviewedID, false)
	if err != nil {
		t.Fatalf("GetDeck(reviewed): %v", err)
	}
	if dkRev.State != "reviewed" || dkRev.Round != 1 {
		t.Fatalf("reviewed deck state=%q round=%d, want reviewed / 1", dkRev.State, dkRev.Round)
	}
	if dkRev.ReviewedAt == nil || !dkRev.ReviewedAt.Equal(filedAt) {
		t.Fatalf("reviewed deck reviewed_at=%v, want %v", dkRev.ReviewedAt, filedAt)
	}
	if dkRev.ReadyAt == nil || !dkRev.ReadyAt.Equal(now) || dkRev.ReadyBy == nil || *dkRev.ReadyBy != agentID || dkRev.ReadySession == nil || *dkRev.ReadySession != sessionID {
		t.Fatalf("reviewed deck ready_* mismatch: at=%v by=%v sess=%v", dkRev.ReadyAt, dkRev.ReadyBy, dkRev.ReadySession)
	}
	wantRevChoices := []domain.DeckChoice{
		{Key: "kept", Label: "Retenu", Resume: false},
		{Key: "to_redo", Label: "À refaire", Resume: true},
		{Key: "discarded", Label: "Écarté", Resume: false},
	}
	if !reflect.DeepEqual(dkRev.Choices, wantRevChoices) {
		t.Fatalf("reviewed deck choices = %+v, want %+v", dkRev.Choices, wantRevChoices)
	}

	// Verify choice_legacy round-trips via domain.DeckChoice.UnmarshalJSON to the exact new choice slice.
	var rawChoice, rawLegacy []byte
	if err := pool.QueryRow(ctx, `SELECT choice, choice_legacy FROM decks WHERE id = $1`, deckReviewedID).Scan(&rawChoice, &rawLegacy); err != nil {
		t.Fatalf("query choice/choice_legacy: %v", err)
	}
	var fromNew, fromLegacy []domain.DeckChoice
	if err := json.Unmarshal(rawChoice, &fromNew); err != nil {
		t.Fatalf("unmarshal new choice: %v", err)
	}
	if err := json.Unmarshal(rawLegacy, &fromLegacy); err != nil {
		t.Fatalf("unmarshal legacy choice: %v", err)
	}
	if !reflect.DeepEqual(fromNew, fromLegacy) {
		t.Fatalf("choice_legacy round-trip mismatch: legacy=%+v new=%+v", fromLegacy, fromNew)
	}

	dkMixed, err := repo.GetDeck(ctx, threadID, deckMixedID, false)
	if err != nil {
		t.Fatalf("GetDeck(mixed): %v", err)
	}
	if dkMixed.State != "ready" || dkMixed.ReviewedAt != nil {
		t.Fatalf("mixed deck state=%q reviewed_at=%v, want ready / nil", dkMixed.State, dkMixed.ReviewedAt)
	}
	wantMixedChoices := []domain.DeckChoice{
		{Key: "to_review", Label: "Review", Resume: false},
		{Key: "valide", Label: "Validé", Resume: false},
		{Key: "rework", Label: "Rework", Resume: true},
	}
	if !reflect.DeepEqual(dkMixed.Choices, wantMixedChoices) {
		t.Fatalf("mixed deck choices = %+v, want %+v", dkMixed.Choices, wantMixedChoices)
	}

	dkAgents, err := repo.GetDeck(ctx, threadID, deckAgentsID, false)
	if err != nil {
		t.Fatalf("GetDeck(agents): %v", err)
	}
	if dkAgents.State != "ready" || dkAgents.ReviewedAt != nil {
		t.Fatalf("agents deck state=%q reviewed_at=%v, want ready / nil", dkAgents.State, dkAgents.ReviewedAt)
	}

	dkFive, err := repo.GetDeck(ctx, threadID, deckFiveID, false)
	if err != nil {
		t.Fatalf("GetDeck(five): %v", err)
	}
	if len(dkFive.Choices) != 5 {
		t.Fatalf("five-choice deck len=%d, want 5", len(dkFive.Choices))
	}

	// Verify decks_choice_check rejects invalid choice shapes.
	if _, err := pool.Exec(ctx, `UPDATE decks SET choice = '[{"key":"only_one","label":"One"}]'::jsonb WHERE id = $1`, deckMixedID); err == nil {
		t.Fatal("expected decks_choice_check to reject 1-entry choice array")
	}
	if _, err := pool.Exec(ctx, `UPDATE decks SET choice = '[{"cle":"a","libelle":"A"},{"cle":"b","libelle":"B"}]'::jsonb WHERE id = $1`, deckMixedID); err == nil {
		t.Fatal("expected decks_choice_check to reject legacy French choice keys")
	}

	// 4. Verify blocks content checksum unchanged and full-text search_vector works.
	var md5After string
	if err := pool.QueryRow(ctx, `SELECT md5(string_agg(coalesce(content, ''), '' ORDER BY id)) FROM blocks`).Scan(&md5After); err != nil {
		t.Fatalf("compute blocks md5 after: %v", err)
	}
	if md5Before != md5After {
		t.Fatalf("blocks content md5 changed: before=%s after=%s", md5Before, md5After)
	}

	var ftsContentHits, ftsCaptionHits int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM blocks WHERE search_vector @@ plainto_tsquery('agora_search', 'unique_fts_token')`).Scan(&ftsContentHits); err != nil {
		t.Fatalf("fts content query: %v", err)
	}
	if ftsContentHits != 1 {
		t.Fatalf("fts content hits = %d, want 1", ftsContentHits)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM blocks WHERE search_vector @@ plainto_tsquery('agora_search', 'unique_caption_token')`).Scan(&ftsCaptionHits); err != nil {
		t.Fatalf("fts caption query: %v", err)
	}
	if ftsCaptionHits != 1 {
		t.Fatalf("fts caption hits = %d, want 1", ftsCaptionHits)
	}

	// 5. Verify GetDocument / ListDocuments read from blocks.content instead of stale documents.content.
	doc, err := repo.GetDocument(ctx, threadID, docID)
	if err != nil {
		t.Fatalf("GetDocument: %v", err)
	}
	if doc.Content != "Fresh block markdown with unique_fts_token" {
		t.Fatalf("GetDocument.Content = %q, want fresh block content", doc.Content)
	}
	docs, err := repo.ListDocuments(ctx, threadID, false, 10)
	if err != nil || len(docs) != 1 || docs[0].Content != "Fresh block markdown with unique_fts_token" {
		t.Fatalf("ListDocuments = (%+v, %v), want fresh block content", docs, err)
	}

	// 6. Verify block_remarks.reply_to and round round-trip through ContentRepo.
	parentRm, err := repo.CreateBlockRemark(ctx, domain.BlockRemark{
		BlockID:   &docBlockID,
		DeckID:    docDeckID,
		ThreadID:  threadID,
		Round:     1,
		Body:      "Parent remark",
		ByAgent:   agentID,
		BySession: &sessionID,
	}, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("CreateBlockRemark(parent): %v", err)
	}
	replyRm, err := repo.CreateBlockRemark(ctx, domain.BlockRemark{
		BlockID:   &docBlockID,
		DeckID:    docDeckID,
		ThreadID:  threadID,
		Round:     2,
		ReplyTo:   &parentRm.ID,
		Body:      "Reply remark",
		ByAgent:   humanAgentID,
		BySession: nil,
	}, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("CreateBlockRemark(reply): %v", err)
	}
	if replyRm.Round != 2 || replyRm.ReplyTo == nil || *replyRm.ReplyTo != parentRm.ID {
		t.Fatalf("reply remark mismatch: round=%d reply_to=%v", replyRm.Round, replyRm.ReplyTo)
	}

	dkDoc, err := repo.GetDeck(ctx, threadID, docDeckID, false)
	if err != nil {
		t.Fatalf("GetDeck(docDeck): %v", err)
	}
	if len(dkDoc.Blocks) != 1 || dkDoc.Blocks[0].Round != 1 || len(dkDoc.Blocks[0].Remarks) != 2 {
		t.Fatalf("docDeck blocks/remarks unexpected: %+v", dkDoc.Blocks)
	}
	gotReply := dkDoc.Blocks[0].Remarks[1]
	if gotReply.Round != 2 || gotReply.ReplyTo == nil || *gotReply.ReplyTo != parentRm.ID {
		t.Fatalf("loaded reply remark mismatch: round=%d reply_to=%v", gotReply.Round, gotReply.ReplyTo)
	}
}
