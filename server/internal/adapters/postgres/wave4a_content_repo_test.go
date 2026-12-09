package postgres_test

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
)

func TestWave4AContentRepoBlockDetailAndBreadcrumbs(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	var userID, machineID, authorID, reviewerID, sessOld, sessNew, threadID, deckID int64
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	must("user", pool.QueryRow(ctx, `INSERT INTO users (login, display_name, email, platform_admin, created_at)
		VALUES ('op', 'Op', 'op@example.test', TRUE, $1) RETURNING id`, now).Scan(&userID))
	must("machine", pool.QueryRow(ctx, `INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'box', 'machine', TRUE, FALSE, $2) RETURNING id`, userID, now).Scan(&machineID))
	must("author", pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'ai', 'author', 'agora', $2, $2) RETURNING id`, machineID, now).Scan(&authorID))
	must("reviewer", pool.QueryRow(ctx, `INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at)
		VALUES ($1, 'human', 'reviewer', 'agora', $2, $3, $3) RETURNING id`, machineID, userID, now).Scan(&reviewerID))
	must("old session", pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, ended_at, end_reason)
		VALUES ($1, 'old01', 'cli', 'poll', $2, $2, $2, 'restarted') RETURNING id`, authorID, now).Scan(&sessOld))
	must("new session", pool.QueryRow(ctx, `INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at)
		VALUES ($1, 'new01', 'cli', 'poll', $2, $2) RETURNING id`, authorID, now).Scan(&sessNew))
	must("thread", pool.QueryRow(ctx, `INSERT INTO threads (subject, owner_user_id, created_by, created_session, state, scope, created_at, last_activity_at)
		VALUES ('Wave 4A repo', $1, $2, $3, 'open', 'personal', $4, $4) RETURNING id`, userID, authorID, sessOld, now).Scan(&threadID))
	must("participant", func() error {
		_, err := pool.Exec(ctx, `INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
			VALUES ($1, $2, $3, 'member', $4)`, threadID, authorID, sessNew, now)
		return err
	}())
	must("handoff", func() error {
		_, err := pool.Exec(ctx, `INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_handle, successor_session_id, handoff_note, done_at)
			VALUES ($1, $2, 'done', 'agent', 'author', $3, 'note', $4)`, sessOld, authorID, sessNew, now)
		return err
	}())
	must("deck", pool.QueryRow(ctx, `INSERT INTO decks (thread_id, title, owner_agent, created_session, created_at, nature, audience, state)
		VALUES ($1, 'Deck', $2, $3, $4, 'decide', 'human', 'draft') RETURNING id`, threadID, authorID, sessOld, now).Scan(&deckID))

	repo := postgres.NewContentRepo(pool)

	sectionContent := "Section title"
	section, err := repo.CreateBlock(ctx, domain.Block{
		DeckID: deckID, ThreadID: threadID, Type: "section", Content: &sectionContent,
		CreatedBy: authorID, CreatedSession: &sessOld, OwnerAgent: authorID,
	}, now)
	must("create section", err)
	if section.Status != nil {
		t.Fatalf("section status = %q, want NULL", *section.Status)
	}
	toReview := "to_review"
	body := "Block body"
	blk, err := repo.CreateBlock(ctx, domain.Block{
		DeckID: deckID, ThreadID: threadID, Type: "text", Content: &body, Status: &toReview,
		CreatedBy: authorID, CreatedSession: &sessOld, OwnerAgent: authorID,
	}, now)
	must("create block", err)
	if blk.Status == nil || *blk.Status != "to_review" {
		t.Fatalf("block status = %v, want to_review", blk.Status)
	}
	if len(blk.Choices) != 0 {
		t.Fatalf("a block created without choices takes none from its deck: %+v", blk.Choices)
	}

	if _, err := repo.CreateBlockRemark(ctx, domain.BlockRemark{
		BlockID: &blk.ID, DeckID: deckID, ThreadID: threadID, Body: "needs work", ByAgent: reviewerID,
	}, now); err != nil {
		t.Fatalf("remark: %v", err)
	}
	if _, err := repo.CreateBlockProposal(ctx, domain.BlockProposal{
		BlockID: blk.ID, DeckID: deckID, ThreadID: threadID, Operation: "edit", Content: &body,
		VersionBase: 1, ByAgent: authorID,
	}, now); err != nil {
		t.Fatalf("proposal: %v", err)
	}

	detail, err := repo.GetBlockDetail(ctx, threadID, blk.ID)
	must("block detail", err)
	if detail.SectionID == nil || *detail.SectionID != section.ID {
		t.Fatalf("section = %v, want %d", detail.SectionID, section.ID)
	}
	if detail.Author.Name != "author" {
		t.Fatalf("author = %q, want author", detail.Author.Name)
	}
	if len(detail.Remarks) != 1 || detail.Remarks[0].Body != "needs work" {
		t.Fatalf("remarks = %+v", detail.Remarks)
	}
	if len(detail.OpenProposals) != 1 {
		t.Fatalf("open proposals = %+v", detail.OpenProposals)
	}
	sectionDetail, err := repo.GetBlockDetail(ctx, threadID, section.ID)
	must("section detail", err)
	if sectionDetail.SectionID != nil {
		t.Fatalf("a section must not report an enclosing section")
	}

	lines, err := repo.ListAgentThreadSessions(ctx, threadID, authorID)
	must("participations", err)
	if len(lines) != 1 || lines[0] == nil || *lines[0] != sessNew {
		t.Fatalf("participations = %v, want [%d]", lines, sessNew)
	}
	chain, err := repo.DoneSessionChain(ctx, sessOld)
	must("chain", err)
	if len(chain) != 2 || chain[0].Alive || !chain[1].Alive || chain[1].SessionID != sessNew {
		t.Fatalf("chain = %+v", chain)
	}
	last := domain.LastLiveSuccessor(chain)
	target, ok := domain.WhomToWake(authorID, &sessOld, reviewerID, lines, chain)
	if !ok || last == nil || target.SessionID == nil || *target.SessionID != sessNew {
		t.Fatalf("wake target = %+v ok=%v", target, ok)
	}

	line := domain.LineBlockRemark("reviewer", blk.ID, threadID, "Wave 4A repo")
	id, err := repo.InsertDeckBreadcrumb(ctx, target.AgentID, target.SessionID, threadID, reviewerID, line, now)
	must("breadcrumb", err)
	var gotLine, gotKind string
	var gotSession, gotThread, gotFrom *int64
	must("read breadcrumb", pool.QueryRow(ctx, `SELECT line, kind, to_session, thread_id, from_agent FROM breadcrumbs WHERE id = $1`, id).
		Scan(&gotLine, &gotKind, &gotSession, &gotThread, &gotFrom))
	if gotLine != line || gotKind != "signal" || gotSession == nil || *gotSession != sessNew ||
		gotThread == nil || *gotThread != threadID || gotFrom == nil || *gotFrom != reviewerID {
		t.Fatalf("breadcrumb row = %q %q %v %v %v", gotLine, gotKind, gotSession, gotThread, gotFrom)
	}
	name, err := repo.GetAgentName(ctx, authorID)
	if err != nil || name != "author" {
		t.Fatalf("agent name = %q, %v", name, err)
	}
}
